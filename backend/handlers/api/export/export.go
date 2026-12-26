// Package export answers the API requests for the coolify.json file of an environment or an application.
package export

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/access"
	"app/internal/cryptreader"
	"app/internal/export"
)

type Handler struct {
	DB *sql.DB
	// Root is the directory of the PHP application, which has the service templates.
	Root string
}

// Environment exports every resource of an environment.
func (h Handler) Environment(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.serve(w, r, p, "e.uuid=$2", "", "Environment not found.")
}

// Application exports one application.
func (h Handler) Application(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.serve(w, r, p, "e.id=(SELECT environment_id FROM applications WHERE uuid=$2 AND deleted_at IS NULL)", r.PathValue("uuid"), "Application not found.")
}

func (h Handler) serve(w http.ResponseWriter, r *http.Request, p access.Principal, where, only, missing string) {
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache, private")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	message := func(status int, text string) { reply(status, map[string]string{"message": text}) }
	tx, err := h.DB.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		message(500, "Server Error")
		return
	}
	defer tx.Rollback()
	// The link names the server that resources use when the file does not name one.
	var s export.Scope
	err = s.Load(r.Context(), tx, p.TeamID, where, r.PathValue("uuid"))
	visible := err == nil && (only == "" && p.CanReadEnvironment(s.ProjectUUID, s.EnvironmentUUID) ||
		only != "" && p.CanReadResource(s.ProjectUUID, s.EnvironmentUUID, only))
	switch {
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		message(500, "Server Error")
		return
	case !visible:
		message(404, missing)
		return
	case !p.Sensitive:
		message(403, "Exporting needs the read:sensitive ability.")
		return
	}
	enc, err := cryptreader.New()
	if err != nil {
		message(500, "Server Error")
		return
	}
	x := export.Exporter{Ctx: r.Context(), Tx: tx, Crypt: enc, Root: h.Root}
	file, err := x.Export(s, p, only)
	if err != nil {
		message(500, "Server Error")
		return
	}
	reply(200, file)
}
