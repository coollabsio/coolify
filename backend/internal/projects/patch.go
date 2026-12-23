package projects

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"app/internal/access"
)

// Patch changes local project metadata only. Never replay a failed commit.
func Patch(w http.ResponseWriter, r *http.Request, db *sql.DB, effects *access.Effects, p access.Principal, uuid string, cloud bool, encode func(*http.Request, map[string]any) ([]byte, error)) {
	fields, ok := validatePatch(w, r)
	if !ok {
		return
	}
	respond := func(status int, body any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	if uuid == "" || uuid == "0" {
		respond(422, map[string]string{"message": "UUID is required."})
		return
	}
	if !visible(p, uuid, "") {
		writeResponse(w, nil, sql.ErrNoRows)
		return
	}
	ctx := r.Context()
	tx, err := effects.Writer.BeginTx(ctx, nil)
	if err != nil {
		writeResponse(w, nil, err)
		return
	}
	defer tx.Rollback()

	// Lock before merging the patch. A concurrent change to an omitted field
	// must survive and the audit must describe the row we actually changed.
	var before summary
	err = tx.QueryRowContext(ctx, `SELECT id,uuid,name,description FROM projects
 WHERE team_id=$1 AND uuid=$2 FOR UPDATE`, p.TeamID, uuid).Scan(&before.ID, &before.UUID, &before.Name, &before.Description)
	if err != nil {
		writeResponse(w, nil, err)
		return
	}
	if !p.CanWriteProject(uuid) {
		tx.Rollback()
		effects.AuditPolicyDenied(r, db, cloud, &p)
		respond(403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
		return
	}
	after := before
	if name, ok := fields["name"]; ok {
		after.Name = *name
	}
	if description, ok := fields["description"]; ok {
		after.Description = description
	}

	changed := before.Name != after.Name || !sameDescription(before.Description, after.Description)
	if changed {
		err = tx.QueryRowContext(ctx, `UPDATE projects SET name=$1,description=$2,
 updated_at=date_trunc('second',clock_timestamp() AT TIME ZONE 'UTC')
 WHERE id=$3 AND team_id=$4 AND uuid=$5 RETURNING name,description`, after.Name, after.Description, before.ID, p.TeamID, uuid).Scan(&after.Name, &after.Description)
		if err == nil {
			err = projectEffects(ctx, tx, p, before, after, r, cloud, encode)
		}
		if err != nil {
			writeResponse(w, nil, errors.New("project update failed"))
			return
		}
	}
	err = tx.Commit()
	if changed {
		// A lost commit acknowledgement can still mean the row changed.
		cacheCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if clearProjectCache(cacheCtx, effects, p) != nil {
			log.Print("cannot clear project search cache")
		}
	}
	if err != nil {
		respond(503, map[string]string{"message": "Project update outcome unknown. Read the project before retrying."})
		return
	}
	respond(201, map[string]any{"uuid": after.UUID, "name": after.Name, "description": after.Description})
}

func sameDescription(a, b *string) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}
