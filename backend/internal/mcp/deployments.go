package mcp

import (
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/redaction"
)

func init() {
	register("list_deployments", "read", listDeployments)
	register("get_deployment", "read", getDeployment)
}

const deploymentColumns = `d.deployment_uuid,a.uuid AS application_uuid,d.application_name,d.server_name,d.status,d.commit,d.commit_message,d.pull_request_id,
 d.force_rebuild,d.is_webhook,d.is_api,d.is_mcp,`

func listDeployments(c *call) (*response, error) {
	const columns = "SELECT " + deploymentColumns + `d.deployment_url,d.created_at,d.updated_at,d.finished_at
 FROM application_deployment_queues d JOIN applications a ON a.id::text=d.application_id WHERE `
	if c.args.Get("application_uuid") != nil {
		uuid, ok := c.text("application_uuid")
		if !ok {
			return c.fail("application_uuid must be a non-empty string.")
		}
		app, err := c.find("application", uuid)
		if err != nil {
			return nil, err
		}
		if app == nil {
			return c.missing("Application", uuid)
		}
		return c.paged(columns+"d.application_id=$1 ORDER BY d.created_at DESC", m("application_uuid", uuid), apiwrite.String(app.id))
	}
	apps, err := c.inventory([]string{"application"}, "", "r.id")
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, app := range apps {
		ids = append(ids, apiwrite.String(app.id))
	}
	statuses, extra := any([]string{"in_progress", "queued"}), m()
	if status, _ := c.args.Get("status").(string); status != "" {
		if statuses = []string{status}; status == "all" {
			statuses = nil
		}
		if status != "0" {
			extra.Set("status", status)
		}
	}
	return c.paged(columns+"d.application_id=ANY($1::text[]) AND ($2::text[] IS NULL OR d.status=ANY($2::text[])) ORDER BY d.id DESC", extra, ids, statuses)
}

func getDeployment(c *call) (*response, error) {
	withLog := truth(c.args.Get("include_log_summary"))
	if withLog {
		if denied, err := c.ensureAbility("read:sensitive"); denied != nil || err != nil {
			return denied, err
		}
	}
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	// Also the deployment of a deleted application, so that a client can follow it to its end.
	data, err := c.one("SELECT "+deploymentColumns+`d.restart_only,d.rollback,d.git_type,d.deployment_url,d.docker_registry_image_tag,d.created_at,d.updated_at,d.finished_at,
 d.logs,p.team_id,p.uuid AS p,e.uuid AS e FROM application_deployment_queues d JOIN applications a ON a.id::text=d.application_id
 JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id WHERE d.deployment_uuid=$1`, uuid)
	if err != nil {
		return nil, err
	}
	if data == nil || data.Get("team_id") != c.p.TeamID || !c.sees(data.Get("p").(string), data.Get("e").(string), data.Get("application_uuid").(string)) {
		return c.missing("Deployment", uuid)
	}
	logs, _ := data.Get("logs").(string)
	data.Delete("logs", "team_id", "p", "e")
	if withLog {
		lines := int64(40)
		if value := c.args.Get("log_lines"); value != nil {
			lines = max(1, min(100, intOf(value)))
		}
		data.Set("log_summary", logSummary(logs, int(lines)))
	}
	application := data.Get("application_uuid").(string)
	return c.success(c.respond(data, []any{
		suggest("get_deployment", m("uuid", uuid), "Deployment details"),
		suggest("get_application", m("uuid", application), "Parent application"),
		suggest("get_logs", m("resource", "application", "uuid", application), "Application logs"),
	}, nil), "resource_uuid", uuid)
}

const maxLogChars = 8000

var lineBreak = regexp.MustCompile(`\r\n|\r|\n`)

func logSummary(raw string, lines int) fields {
	none := m("available", false, "lines", 0, "truncated", false, "text", nil)
	if phpvalue.Trim(raw) == "" {
		return none
	}
	redact := redaction.Secrets{}.Redact
	last := func(all []string) (string, int, bool) {
		tail := all[max(0, len(all)-lines):]
		text := strings.Join(tail, "\n")
		return text[max(0, len(text)-maxLogChars):], len(tail), len(all) > lines || len(text) > maxLogChars
	}
	decoded, err := apiwrite.Decode([]byte(raw))
	if err != nil {
		text, _, truncated := last(lineBreak.Split(redact(raw), -1))
		return m("available", true, "lines", strings.Count(text, "\n")+1, "truncated", truncated, "text", text)
	}
	var entries []any
	switch v := decoded.(type) {
	case []any:
		entries = v
	case fields:
		for _, key := range v.Keys() {
			entries = append(entries, v.Get(key))
		}
	default:
		return none
	}
	var outputs []string
	for _, item := range entries {
		entry, ok := item.(fields)
		if !ok || apiwrite.Bool(entry.Get("hidden")) {
			continue
		}
		line := redact(apiwrite.String(entry.Get("output")))
		if kind := entry.Get("type"); kind == "stderr" || kind == "error" {
			line = "[err] " + line
		}
		if phpvalue.Trim(line) != "" {
			outputs = append(outputs, line)
		}
	}
	text, count, truncated := last(outputs)
	return m("available", true, "lines", count, "truncated", truncated, "text", text)
}
