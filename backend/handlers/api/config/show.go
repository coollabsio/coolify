// Package config has the API actions of coolify.json: the link of an
// environment, its last 50 revisions, plans and templates.
package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/access"
	"app/internal/api"
)

// ShowLink gives the coolify.json link of an environment.
func ShowLink(c *api.Context) { show(c, false) }

// LinkRevisions lists the last revisions of a link.
func LinkRevisions(c *api.Context) { show(c, true) }

func show(c *api.Context, revisions bool) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.Header().Set("Cache-Control", "no-cache, private")
	data, err := load(c.R.Context(), c.DB, c.P, c.R.PathValue("uuid"), revisions)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.W.WriteHeader(http.StatusNotFound)
		data = map[string]string{"message": "Link not found."}
	case err != nil:
		c.W.WriteHeader(http.StatusInternalServerError)
		data = map[string]string{"message": "Server Error"}
	}
	json.NewEncoder(c.W).Encode(data)
}

// Never select the webhook secret, source credentials or file contents.
// Recheck the team for both the linked server and its destination.
const linkQuery = `SELECT l.id, json_build_object(
 'uuid',l.uuid,'mode',l.mode,'project',p.name,'environment',e.name,'environment_uuid',e.uuid,
 'repository',l.repository,'branch',l.branch,'file_path',l.file_path,
 'server_uuid',s.uuid,'destination_uuid',coalesce(d.uuid,sw.uuid),'auto_apply',l.auto_apply,
 'suspended_at',to_char(l.suspended_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
 'last_applied_revision_uuid',last.uuid,
 'created_at',to_char(l.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
 FROM environment_config_links l
 JOIN environments e ON e.id=l.environment_id
 JOIN projects p ON p.id=e.project_id
 LEFT JOIN servers s ON s.id=l.read_server_id AND s.team_id=p.team_id AND s.deleted_at IS NULL
 LEFT JOIN standalone_dockers d ON d.id=l.destination_id AND d.server_id=s.id AND l.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers sw ON sw.id=l.destination_id AND sw.server_id=s.id AND l.destination_type='App\Models\SwarmDocker'
 LEFT JOIN environment_config_revisions last ON last.id=l.last_applied_revision_id AND last.link_id=l.id
 WHERE p.team_id=$1 AND l.uuid=$2`

func load(ctx context.Context, db *sql.DB, p access.Principal, uuid string, revisions bool) (any, error) {
	var id int64
	var result json.RawMessage
	if err := db.QueryRowContext(ctx, linkQuery, p.TeamID, uuid).Scan(&id, &result); err != nil {
		return nil, err
	}
	if !revisions {
		return result, nil
	}
	rows, err := db.QueryContext(ctx, revisionsQuery, id, p.TeamID, p.Sensitive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []json.RawMessage{}
	for rows.Next() {
		var revision json.RawMessage
		if err := rows.Scan(&revision); err != nil {
			return nil, err
		}
		list = append(list, revision)
	}
	return list, rows.Err()
}

// Match ConfigPlanView::withoutValues in the database so ordinary reads
// never receive the original "from" and "to" values.
const revisionsQuery = `SELECT json_build_object(
 'uuid',r.uuid,'trigger',r.trigger,'commit_sha',r.commit_sha,'file_hash',r.file_hash,
 'status',r.status,'error',r.error,'plan',
 CASE WHEN r.plan IS NULL OR r.plan::jsonb='null' THEN NULL
 WHEN $3 THEN r.plan::jsonb
 ELSE (CASE WHEN jsonb_typeof(r.plan::jsonb)='object' THEN r.plan::jsonb ELSE '{}'::jsonb END)
 || jsonb_build_object('changes',coalesce((
 SELECT jsonb_agg((CASE WHEN jsonb_typeof(change)='object' THEN change ELSE '{}'::jsonb END) || '{"secret":true,"from":null,"to":null}'::jsonb ORDER BY n)
 FROM jsonb_array_elements(nullif(r.plan::jsonb->'changes','null'::jsonb)) WITH ORDINALITY AS c(change,n)
 ),'[]'::jsonb)) END,
 'approved_at',to_char(r.approved_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
 'applied_at',to_char(r.applied_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
 'created_at',to_char(r.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
 FROM environment_config_revisions r
 JOIN environment_config_links l ON l.id=r.link_id
 JOIN environments e ON e.id=l.environment_id
 JOIN projects p ON p.id=e.project_id
 WHERE l.id=$1 AND p.team_id=$2
 ORDER BY r.id DESC LIMIT 50`
