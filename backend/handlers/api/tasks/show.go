// Package tasks serves scheduled tasks and their execution history through the API. It ports ScheduledTasksController.
package tasks

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	"app/internal/api"
	"app/internal/apipage"
)

func ApplicationTasks(c *api.Context)      { show(c, application, taskRows) }
func ApplicationExecutions(c *api.Context) { show(c, application, executionRows) }
func ServiceTasks(c *api.Context)          { show(c, service, taskRows) }
func ServiceExecutions(c *api.Context)     { show(c, service, executionRows) }

// parent is a kind of resource that has tasks.
type parent struct{ table, condition, missing string }

var (
	application = parent{"applications", "application_id=$2 AND service_id IS NULL", "Application not found."}
	service     = parent{"services", "service_id=$2 AND application_id IS NULL", "Service not found."}
)

// request is a request for the tasks of a resource that the caller can read.
type request struct {
	*api.Context
	tx        *sql.Tx
	id        int64  // The id of the resource.
	filter    string // The tasks of the resource, with the team as $1 and the id as $2.
	sensitive bool
}

type refusal struct {
	code int
	body any
}

func show(c *api.Context, kind parent, query func(*request) (*sql.Rows, *refusal, error)) {
	w, r, p := c.W, c.R, c.P
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	reply := func(code int, body any) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(body)
	}
	failed := func() { reply(500, map[string]string{"message": "Server Error"}) }
	// Keep the permission check, task ownership, total and page in one snapshot.
	ctx := r.Context()
	tx, err := c.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		failed()
		return
	}
	defer tx.Rollback()

	var id int64
	var project, environment string
	uuid := r.PathValue("uuid")
	err = tx.QueryRowContext(ctx, `
 SELECT r.id, p.uuid, e.uuid FROM `+kind.table+` r
 JOIN environments e ON e.id=r.environment_id
 JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND r.uuid=$2 AND r.deleted_at IS NULL`, p.TeamID, uuid).Scan(&id, &project, &environment)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !p.CanReadResource(project, environment, uuid)) {
		reply(404, map[string]string{"message": kind.missing})
		return
	}
	if err != nil {
		failed()
		return
	}

	// The API hides IDs, worker host and parent relations. Never select
	// commands or output when the resource's sensitive grant is missing.
	rows, refused, err := query(&request{c, tx, id, " FROM scheduled_tasks WHERE team_id=$1 AND " + kind.condition, p.CanReadResourceSecrets(project, environment, uuid)})
	if refused != nil {
		reply(refused.code, refused.body)
		return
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

func taskRows(r *request) (*sql.Rows, *refusal, error) {
	fields := taskFields
	if r.sensitive {
		fields += ", command"
	}
	rows, err := r.tx.QueryContext(r.R.Context(), "SELECT row_to_json(t) FROM (SELECT "+fields+r.filter+" ORDER BY name,id) t", r.P.TeamID, r.id)
	return rows, nil, err
}

func executionRows(r *request) (*sql.Rows, *refusal, error) {
	ctx := r.R.Context()
	var taskID int64
	err := r.tx.QueryRowContext(ctx, "SELECT id"+r.filter+" AND uuid=$3", r.P.TeamID, r.id, r.R.PathValue("task_uuid")).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &refusal{404, map[string]string{"message": "Scheduled task not found."}}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	limit, offset, invalid := apipage.Pagination(r.R.URL.RawQuery)
	if invalid != nil {
		return nil, &refusal{422, invalid}, nil
	}
	fields := executionFields
	if r.sensitive {
		fields += ", message"
	}
	query := "SELECT " + fields + " FROM scheduled_task_executions WHERE scheduled_task_id=$1 ORDER BY created_at DESC,id DESC"
	args := []any{taskID}
	if limit > 0 {
		var total int64
		if err := r.tx.QueryRowContext(ctx, "SELECT count(*) FROM scheduled_task_executions WHERE scheduled_task_id=$1", taskID).Scan(&total); err != nil {
			return nil, nil, err
		}
		r.W.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
		query += " LIMIT $2 OFFSET $3"
		args = append(args, limit, offset)
	}
	rows, err := r.tx.QueryContext(ctx, "SELECT row_to_json(t) FROM ("+query+") t", args...)
	return rows, nil, err
}

const timestamps = `to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
 to_char(updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at`

const taskFields = `uuid, enabled, name, frequency, container, timeout, use_shell, consecutive_failures,
 to_char(failing_since,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS failing_since, disabled_reason, ` + timestamps

const executionFields = `uuid, status, retry_count, duration::float8 AS duration, error_details,
 to_char(started_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS started_at,
 to_char(finished_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS finished_at, ` + timestamps
