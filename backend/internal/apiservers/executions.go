package apiservers

import (
	"database/sql"
	"net/http"
	"strconv"

	"app/internal/access"
	"app/internal/apipage"
)

func executions(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, uuid string) (any, error) {
	ctx := r.Context()
	var id, total int64
	if err := db.QueryRowContext(ctx, `SELECT s.id,count(d.id) FROM servers s LEFT JOIN docker_cleanup_executions d ON d.server_id=s.id
   WHERE s.team_id=$1 AND s.uuid=$2 AND s.deleted_at IS NULL GROUP BY s.id`, p.TeamID, uuid).Scan(&id, &total); err != nil {
		return nil, err
	}
	limit, offset, failure := apipage.WithDefault(r.URL.RawQuery, 20)
	if failure != nil {
		w.WriteHeader(422)
		return failure, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT uuid,status,message,to_char(finished_at,'YYYY-MM-DD HH24:MI:SS'),
  to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),to_char(updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
  FROM docker_cleanup_executions WHERE server_id=$1 ORDER BY created_at DESC,id DESC LIMIT $2 OFFSET $3`, id, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []object{}
	for rows.Next() {
		var uuid, status, message, finished, created, updated *string
		if err := rows.Scan(&uuid, &status, &message, &finished, &created, &updated); err != nil {
			return nil, err
		}
		items = append(items, object{"uuid": uuid, "status": status, "message": message, "finished_at": finished, "created_at": created, "updated_at": updated})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
	return items, nil
}
