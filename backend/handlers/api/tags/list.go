package tags

import (
	"context"
	"database/sql"
)

type tag struct {
	UUID      string  `json:"uuid"`
	Name      string  `json:"name"`
	CreatedAt *string `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
}

func List(ctx context.Context, db *sql.DB, teamID int64) ([]tag, error) {
	rows, err := db.QueryContext(ctx, `SELECT uuid, name,
        to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'), to_char(updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
        FROM tags WHERE team_id=$1 ORDER BY name,id`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []tag{}
	for rows.Next() {
		var t tag
		if err := rows.Scan(&t.UUID, &t.Name, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	return result, rows.Err()
}
