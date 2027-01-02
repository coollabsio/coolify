// Package export answers the API requests for the coolify.json file of an environment or an application.
package export

import (
	"database/sql"
	"errors"

	"app/internal/api"
	"app/internal/apipage"
	"app/internal/config"
	"app/internal/cryptreader"
	"app/internal/export"
	"app/internal/sqltext"
)

// Environment exports every resource of an environment.
func Environment(c *api.Context) {
	serve(c, "e.uuid=$2", "", "Environment not found.")
}

// Application exports one application.
func Application(c *api.Context) {
	serve(c, "e.id=(SELECT environment_id FROM applications WHERE uuid=$2 AND deleted_at IS NULL)", c.R.PathValue("uuid"), "Application not found.")
}

func serve(c *api.Context, where sqltext.SQL, only, missing string) {
	tx, err := c.DB.BeginTx(c.R.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	defer tx.Rollback()
	// The link names the server that resources use when the file does not name one.
	var s export.Scope
	err = s.Load(c.R.Context(), tx, c.P.TeamID, where, c.R.PathValue("uuid"))
	visible := err == nil && (only == "" && c.P.CanReadEnvironment(s.ProjectUUID, s.EnvironmentUUID) ||
		only != "" && c.P.CanReadResource(s.ProjectUUID, s.EnvironmentUUID, only))
	switch {
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		apipage.Failed(c.W)
		return
	case !visible:
		apipage.Message(c.W, 404, missing)
		return
	case !c.P.Sensitive:
		apipage.Message(c.W, 403, "Exporting needs the read:sensitive ability.")
		return
	}
	enc, err := cryptreader.New()
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	// The directory of the PHP application has the service templates.
	root := config.Get().Paths.Root
	x := export.Exporter{Ctx: c.R.Context(), Tx: tx, Crypt: enc, Root: root}
	file, err := x.Export(s, c.P, only)
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	apipage.Write(c.W, 200, file)
}
