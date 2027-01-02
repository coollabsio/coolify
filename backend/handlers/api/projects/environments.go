package projects

import (
	"context"
	"database/sql"
	"errors"

	"app/internal/access"
	"app/internal/api"
	"app/internal/sqltext"
)

var errMissingUUID = errors.New("missing project UUID")

type environmentSummary struct {
	ID   int64  `json:"id"`
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// Environments lists the environments of a project.
func Environments(c *api.Context) {
	result, err := environments(c.R.Context(), c.DB, c.P, c.R.PathValue("uuid"))
	writeResponse(c.W, result, err)
}

func environments(ctx context.Context, db *sqltext.DB, p access.Principal, uuid string) ([]environmentSummary, error) {
	if uuid == "" || uuid == "0" {
		return nil, errMissingUUID
	}
	if !visible(p, uuid, "") {
		return nil, sql.ErrNoRows
	}
	// A visible project with no environments returns [], a missing project returns 404.
	rows, err := db.QueryContext(ctx, `SELECT e.id, e.uuid, e.name
		FROM projects p LEFT JOIN environments e ON e.project_id=p.id
		WHERE p.team_id=$1 AND p.uuid=$2 ORDER BY e.id`, p.TeamID, uuid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := false
	result := []environmentSummary{}
	for rows.Next() {
		found = true
		var id sql.NullInt64
		var child, name sql.NullString
		if err := rows.Scan(&id, &child, &name); err != nil {
			return nil, err
		}
		if id.Valid && child.Valid && child.String != "" && visible(p, uuid, child.String) {
			result = append(result, environmentSummary{ID: id.Int64, UUID: child.String, Name: name.String})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, sql.ErrNoRows
	}
	return result, nil
}
