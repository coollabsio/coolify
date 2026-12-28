package applications

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"app/handlers/api/deployments"
	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiwrite"
)

type previewDomain struct {
	Name     string `json:"name"`
	Domain   any    `json:"domain"`
	Redirect any    `json:"redirect"`
}

// PHP's json_decode preserves object order, which determines the order of the
// returned list. Decode keys in sequence and project only the two public values.
func previewComposeDomains(raw string) []previewDomain {
	if !json.Valid([]byte(raw)) {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	first, err := decoder.Token()
	if err != nil || (first != json.Delim('{') && first != json.Delim('[')) {
		return nil
	}
	result := []previewDomain{}
	for decoder.More() {
		name := strconv.Itoa(len(result))
		if first == json.Delim('{') {
			key, err := decoder.Token()
			if err != nil {
				return nil
			}
			name = key.(string)
		}
		var entry any
		if decoder.Decode(&entry) != nil {
			return nil
		}
		fields, _ := entry.(map[string]any)
		value := fields["domain"]
		switch value {
		case "", "0", false, json.Number("0"):
			value = nil
		}
		result = append(result, previewDomain{name, value, fields["redirect"]})
	}
	return result
}

const previewRows = ` FROM application_previews v
    JOIN applications a ON a.id=v.application_id` + deployments.Ownership + `
    LEFT JOIN application_settings s ON s.application_id=a.id
    WHERE p.team_id=$1 AND a.id=$2 AND p.uuid=$3 AND e.uuid=$4 AND a.deleted_at IS NULL AND v.deleted_at IS NULL`

const previewFields = `
SELECT json_build_object(
    'uuid',v.uuid,'pull_request_id',v.pull_request_id,
    'pull_request_html_url',nullif(nullif(v.pull_request_html_url,''),'0'),'git_type',v.git_type,
    'status',v.status,'domains',v.fqdn,
    'domain_port_overrides',CASE WHEN v.domain_port_overrides::jsonb='{}'::jsonb THEN '[]'::json ELSE v.domain_port_overrides END,
    'docker_registry_image_tag',v.docker_registry_image_tag,'last_online_at',v.last_online_at::text,
    'is_fork_pull_request',v.is_fork_pull_request,
    'approval_status',CASE
        WHEN btrim(v.pending_approval_commit) <> '' AND NOT (coalesce(s.is_pr_deployments_public_enabled,false)
            AND NOT coalesce(s.is_pr_deployments_public_approval_required,false)) THEN 'waiting_for_approval'
        WHEN btrim(v.approved_commit) <> '' THEN 'approved' END,
    'pending_approval_commit',v.pending_approval_commit,'approved_commit',v.approved_commit,
    'approved_at',to_char(v.approved_at, 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
    'created_at',to_char(v.created_at, 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
    'updated_at',to_char(v.updated_at, 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
), coalesce(v.docker_compose_domains::text,'') `

// Previews lists the previews of an application.
func Previews(c *api.Context) {
	app, ok := deployments.FindApplication(c)
	if !ok {
		return
	}
	args := []any{c.P.TeamID, app.ID, app.Project, app.Environment}
	limit, offset, invalid := apipage.Pagination(c.R.URL.RawQuery)
	if invalid != nil {
		deployments.Respond(c.W, 422, invalid)
		return
	}
	query := previewFields + previewRows + " ORDER BY v.pull_request_id DESC,v.id DESC"
	var total *int64
	if limit != 0 {
		total = new(int64)
		if err := c.DB.QueryRowContext(c.R.Context(), "SELECT count(*)"+previewRows, args...).Scan(total); err != nil {
			deployments.Failed(c.W)
			return
		}
		query += " LIMIT $5 OFFSET $6"
		args = append(args, limit, offset)
	}
	previews, ok := readPreviews(c, query, args...)
	if !ok {
		return
	}
	if total != nil {
		c.W.Header().Set("X-Total-Count", strconv.FormatInt(*total, 10))
	}
	deployments.Respond(c.W, 200, previews)
}

// ShowPreview gives the preview of one pull request.
func ShowPreview(c *api.Context) {
	app, ok := deployments.FindApplication(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.R.PathValue("pull_request_id"), 10, 31)
	if err != nil || id == 0 {
		deployments.Reject(c.W, 422, "Invalid pull_request_id.")
		return
	}
	previews, ok := readPreviews(c, previewFields+previewRows+" AND v.pull_request_id=$5 LIMIT 1", c.P.TeamID, app.ID, app.Project, app.Environment, int64(id))
	if !ok {
		return
	}
	if len(previews) == 0 {
		deployments.Reject(c.W, 404, "Preview not found.")
		return
	}
	deployments.Respond(c.W, 200, previews[0])
}

// readPreviews answers the request itself when the query fails.
func readPreviews(c *api.Context, query string, args ...any) ([]map[string]json.RawMessage, bool) {
	rows, err := c.DB.QueryContext(c.R.Context(), query, args...)
	if err != nil {
		deployments.Failed(c.W)
		return nil, false
	}
	defer rows.Close()
	previews := []map[string]json.RawMessage{}
	for rows.Next() {
		var data []byte
		var raw string
		var item map[string]json.RawMessage
		if rows.Scan(&data, &raw) != nil || json.Unmarshal(data, &item) != nil {
			deployments.Failed(c.W)
			return nil, false
		}
		item["docker_compose_domains"], err = json.Marshal(previewComposeDomains(raw))
		if err != nil {
			deployments.Failed(c.W)
			return nil, false
		}
		previews = append(previews, item)
	}
	if rows.Err() != nil {
		deployments.Failed(c.W)
		return nil, false
	}
	return previews, true
}

// PreviewJSON is formatPreview() for a write route, which reads the row in its
// own transaction.
func PreviewJSON(ctx context.Context, tx apiwrite.Querier, id int64) (json.RawMessage, error) {
	var data []byte
	var raw string
	err := tx.QueryRowContext(ctx, previewFields+` FROM application_previews v
    LEFT JOIN application_settings s ON s.application_id=v.application_id WHERE v.id=$1`, id).Scan(&data, &raw)
	if err != nil {
		return nil, err
	}
	var item map[string]json.RawMessage
	if err := json.Unmarshal(data, &item); err != nil {
		return nil, err
	}
	if item["docker_compose_domains"], err = json.Marshal(previewComposeDomains(raw)); err != nil {
		return nil, err
	}
	return json.Marshal(item)
}
