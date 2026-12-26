// Package deployments lists, starts and cancels deployments through the API. It ports DeployController.
package deployments

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apipage"
)

func Respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func Reject(w http.ResponseWriter, status int, message string) {
	Respond(w, status, map[string]string{"message": message})
}

func Failed(w http.ResponseWriter) { Reject(w, http.StatusInternalServerError, "Server Error") }

const Ownership = ` JOIN environments e ON e.id=a.environment_id
    JOIN projects p ON p.id=e.project_id `

type application struct {
	ID                         int64
	Project, Environment, uuid string
}

func FindApplication(c *api.Context) (application, bool) {
	var app application
	err := c.DB.QueryRowContext(c.R.Context(), `SELECT a.id,p.uuid,e.uuid,a.uuid FROM applications a`+Ownership+
		`WHERE p.team_id=$1 AND a.uuid=$2 AND a.deleted_at IS NULL`, c.P.TeamID, c.R.PathValue("uuid")).Scan(&app.ID, &app.Project, &app.Environment, &app.uuid)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !c.P.CanReadResource(app.Project, app.Environment, app.uuid)) {
		Reject(c.W, 404, "Application not found.")
		return application{}, false
	}
	if err != nil {
		Failed(c.W)
		return application{}, false
	}
	return app, true
}

// The application_id on deployments is text, even on PostgreSQL. Exclude
// configuration snapshots and diffs in SQL for every token. Read logs through
// a separate field so the subsequent resource policy can omit the key entirely.
const deploymentQuery = `
SELECT p.uuid, e.uuid, a.uuid, a.deleted_at IS NOT NULL, row_to_json(item),
    CASE WHEN $2 THEN d.logs END
FROM application_deployment_queues d
JOIN applications a ON a.id::text = d.application_id` + Ownership + `
CROSS JOIN LATERAL (
    SELECT d.id,d.application_id,d.deployment_uuid,d.pull_request_id,d.docker_registry_image_tag,
      d.configuration_hash,d.force_rebuild,d.commit,d.status,d.is_webhook,d.is_api,d.is_mcp,
      d.current_process_id,d.restart_only,d.git_type,d.server_id,d.application_name,d.server_name,
      d.deployment_url,d.destination_id,d.only_this_server,d.parent_deployment_uuid,d.rollback,
      d.commit_message,d.github_deployment_id,d.github_deployment_state,d.build_server_id,d.horizon_job_id,d.horizon_job_worker,
      CASE WHEN d.scan_gate_result='{}'::jsonb THEN '[]'::jsonb ELSE d.scan_gate_result END AS scan_gate_result,
      d.scan_gate_bypassed_by,
      to_char(d.finished_at, 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS finished_at,
      to_char(d.deploy_started_at, 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS deploy_started_at,
      to_char(d.created_at, 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
      to_char(d.updated_at, 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at
) item
WHERE p.team_id=$1 `

func deployments(ctx context.Context, db *sql.DB, p access.Principal, where string, args ...any) ([]json.RawMessage, error) {
	params := append([]any{p.TeamID, p.HasAbility("read:sensitive")}, args...)
	rows, err := db.QueryContext(ctx, deploymentQuery+where, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var project, environment, app string
		var deleted bool
		var body []byte
		var logs *string
		if err := rows.Scan(&project, &environment, &app, &deleted, &body, &logs); err != nil {
			return nil, err
		}
		// PHP lists queued deployments of deleted apps only for whole-team tokens.
		if (deleted && len(p.Layers) != 0) || !p.CanReadResource(project, environment, app) {
			continue
		}
		if p.CanReadResourceSecrets(project, environment, app) && (!deleted || p.Sensitive) {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(body, &fields); err != nil {
				return nil, err
			}
			fields["logs"], err = json.Marshal(logs)
			if err != nil {
				return nil, err
			}
			body, err = json.Marshal(fields)
			if err != nil {
				return nil, err
			}
		}
		items = append(items, body)
	}
	return items, rows.Err()
}

// Index lists the queued and running deployments of the team.
func Index(c *api.Context) {
	items, err := deployments(c.R.Context(), c.DB, c.P, `AND d.status IN ('in_progress','queued') ORDER BY d.id`)
	if err != nil {
		Failed(c.W)
		return
	}
	Respond(c.W, 200, items)
}

// Show gives one deployment.
func Show(c *api.Context) {
	uuid := c.R.PathValue("uuid")
	if uuid == "" || uuid == "0" {
		Reject(c.W, 400, "UUID is required.")
		return
	}
	items, err := deployments(c.R.Context(), c.DB, c.P, `AND d.deployment_uuid=$3 AND a.deleted_at IS NULL`, uuid)
	if err != nil {
		Failed(c.W)
		return
	}
	if len(items) == 0 {
		Reject(c.W, 404, "Deployment not found.")
		return
	}
	Respond(c.W, 200, items[0])
}

// History lists the deployments of an application.
func History(c *api.Context) {
	limit, offset, invalid := apipage.DeploymentHistory(c.R.URL.RawQuery)
	if invalid != nil {
		Respond(c.W, 422, invalid)
		return
	}
	app, ok := FindApplication(c)
	if !ok {
		return
	}
	var count int64
	err := c.DB.QueryRowContext(c.R.Context(), `SELECT count(*) FROM application_deployment_queues d
        JOIN applications a ON a.id::text=d.application_id`+Ownership+`
        WHERE p.team_id=$1 AND a.id=$2 AND p.uuid=$3 AND e.uuid=$4 AND a.deleted_at IS NULL`,
		c.P.TeamID, app.ID, app.Project, app.Environment).Scan(&count)
	if err != nil {
		Failed(c.W)
		return
	}
	items, err := deployments(c.R.Context(), c.DB, c.P, `AND a.id=$3 AND a.deleted_at IS NULL
        ORDER BY d.created_at DESC,d.id DESC LIMIT $4 OFFSET $5`, app.ID, limit, offset)
	if err != nil {
		Failed(c.W)
		return
	}
	Respond(c.W, 200, map[string]any{"count": count, "deployments": items})
}
