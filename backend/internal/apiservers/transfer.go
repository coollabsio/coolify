package apiservers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/access"
	"app/internal/phpvalue"
)

// Transfer returns the saved state of a server transfer. The log and the error
// can name hosts and credential problems, so members see only the state.
func Transfer(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache, private")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	var uuid string
	var raw []byte
	err := db.QueryRowContext(r.Context(), `SELECT uuid,server_metadata FROM servers
        WHERE team_id=$1 AND uuid=$2 AND deleted_at IS NULL`, p.TeamID, r.PathValue("uuid")).Scan(&uuid, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		reply(404, map[string]string{"message": "Server not found."})
		return
	}
	var decoded any
	if err == nil && raw != nil {
		decoded, err = phpvalue.Decode(raw)
	}
	if err != nil {
		reply(500, map[string]string{"message": "Server Error"})
		return
	}
	metadata, _ := decoded.(*phpvalue.Map)
	transfer := phpvalue.New()
	saved := metadata.Child("transfer")
	for _, key := range []string{"status", "export_id", "imported_at", "claimed_at", "transferred_at", "target_instance_url"} {
		if saved.Has(key) {
			transfer.Set(key, saved.Get(key))
		}
	}
	if migration := metadata.Child("migration"); migration != nil && !p.Admin {
		migration.Delete("log", "error")
	}
	reply(200, map[string]any{"server_uuid": uuid, "transfer": transfer, "migration": metadata.Get("migration")})
}
