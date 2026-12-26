// Package tasks serves scheduled tasks and their execution history through the API. It ports ScheduledTasksController.
package tasks

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"app/internal/access"
	"app/internal/apipage"
)

type resource int

const (
	Application resource = iota
	Service
)

func (kind resource) Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	reply := func(code int, body any) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(body)
	}
	failed := func() { reply(500, map[string]string{"message": "Server Error"}) }
	table, condition, missing := "applications", "application_id=$2 AND service_id IS NULL", "Application not found."
	if kind == Service {
		table, condition, missing = "services", "service_id=$2 AND application_id IS NULL", "Service not found."
	}
	// Keep the permission check, task ownership, total and page in one snapshot.
	ctx := r.Context()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		failed()
		return
	}
	defer tx.Rollback()

	var id int64
	var project, environment string
	uuid := r.PathValue("uuid")
	err = tx.QueryRowContext(ctx, `
 SELECT r.id, p.uuid, e.uuid FROM `+table+` r
 JOIN environments e ON e.id=r.environment_id
 JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND r.uuid=$2 AND r.deleted_at IS NULL`, p.TeamID, uuid).Scan(&id, &project, &environment)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !p.CanReadResource(project, environment, uuid)) {
		reply(404, map[string]string{"message": missing})
		return
	}
	if err != nil {
		failed()
		return
	}

	// The API hides IDs, worker host and parent relations. Never select
	// commands or output when the resource's sensitive grant is missing.
	sensitive := p.CanReadResourceSecrets(project, environment, uuid)
	filter := " FROM scheduled_tasks WHERE team_id=$1 AND " + condition
	task := r.PathValue("task_uuid")
	var rows *sql.Rows
	if task == "" {
		fields := taskFields
		if sensitive {
			fields += ", command"
		}
		rows, err = tx.QueryContext(ctx, "SELECT row_to_json(t) FROM (SELECT "+fields+filter+" ORDER BY name,id) t", p.TeamID, id)
	} else {
		var taskID int64
		err = tx.QueryRowContext(ctx, "SELECT id"+filter+" AND uuid=$3", p.TeamID, id, task).Scan(&taskID)
		if errors.Is(err, sql.ErrNoRows) {
			reply(404, map[string]string{"message": "Scheduled task not found."})
			return
		}
		if err != nil {
			failed()
			return
		}
		limit, offset, invalid := apipage.Pagination(r.URL.RawQuery)
		if invalid != nil {
			reply(422, invalid)
			return
		}
		fields := executionFields
		if sensitive {
			fields += ", message"
		}
		query := "SELECT " + fields + " FROM scheduled_task_executions WHERE scheduled_task_id=$1 ORDER BY created_at DESC,id DESC"
		args := []any{taskID}
		if limit > 0 {
			var total int64
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM scheduled_task_executions WHERE scheduled_task_id=$1", taskID).Scan(&total); err != nil {
				failed()
				return
			}
			w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
			query += " LIMIT $2 OFFSET $3"
			args = append(args, limit, offset)
		}
		rows, err = tx.QueryContext(ctx, "SELECT row_to_json(t) FROM ("+query+") t", args...)
	}
	if err != nil {
		failed()
		return
	}
	defer rows.Close()
	result := []json.RawMessage{}
	for rows.Next() {
		var item json.RawMessage
		if err := rows.Scan(&item); err != nil {
			failed()
			return
		}
		result = append(result, item)
	}
	if rows.Err() != nil {
		failed()
		return
	}
	reply(200, result)
}

const timestamps = `to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
 to_char(updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at`

const taskFields = `uuid, enabled, name, frequency, container, timeout, use_shell, consecutive_failures,
 to_char(failing_since,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS failing_since, disabled_reason, ` + timestamps

const executionFields = `uuid, status, retry_count, duration::float8 AS duration, error_details,
 to_char(started_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS started_at,
 to_char(finished_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS finished_at, ` + timestamps
