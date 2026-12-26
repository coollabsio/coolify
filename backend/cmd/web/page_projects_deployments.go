package main

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { app.Handle("deployments.index", deploymentsPage) })
}

// teamDeployments selects the deployments of the applications of team $1, also of deleted ones. A server that moved to
// another team keeps its old deployments, so the server does not count.
const teamDeployments = `q.application_id IN (SELECT a.id::text FROM applications a JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1)`

// deploymentStatus is LoadDashboardDeployments::statusMeta(): the label and the type of the badge.
func deploymentStatus(status string, gate []byte) (label, kind string) {
	var result struct{ Blocked any }
	if json.Unmarshal(gate, &result) == nil && apiwrite.Bool(result.Blocked) {
		return "Blocked", "error"
	}
	switch status {
	case "finished":
		return "Success", "success"
	case "in_progress":
		return "In progress", "warning"
	case "queued":
		return "Queued", "warning"
	case "failed":
		return "Failed", "error"
	case "cancelled-by-user":
		return "Cancelled", "neutral"
	}
	return apiwrite.Headline(status), "neutral"
}

func dayDateTime(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time.UTC().Format("Mon, Jan 2, 2006 3:04 PM")
}

func ago(t sql.NullTime, now time.Time) any {
	if !t.Valid {
		return nil
	}
	return phptime.Ago(t.Time, now)
}

// parents joins the names that PHP finds true.
func parents(separator string, names ...string) string {
	return strings.Join(slices.DeleteFunc(names, func(name string) bool { return !apiwrite.Bool(name) }), separator)
}

func filterOptions(all string, options []inertia.Props) []inertia.Props {
	return append([]inertia.Props{inertia.P("value", "all", "label", all)}, options...)
}

func option(value, label string) inertia.Props { return inertia.P("value", value, "label", label) }

func deploymentsPage(c *webauth.Context) (*webauth.Response, error) {
	filter := func(name string) string {
		if value := c.Input.String(name); value != "" || name == "search" {
			return value
		}
		return "all"
	}
	search, project, server, source, status := filter("search"), filter("project"), filter("server"), filter("source"), filter("status")
	perPage := max(10, min(100, apiwrite.Int(c.Input.String("perPage"))))

	choices := func(all, query string) (any, error) {
		var options []inertia.Props
		err := webshell.Rows(c, query, func(rows *sql.Rows) error {
			var value, label string
			err := rows.Scan(&value, &label)
			options = append(options, option(value, label))
			return err
		}, c.Team.ID)
		if err != nil || len(options) < 2 {
			return nil, err
		}
		return filterOptions(all, options), nil
	}
	projects, err := choices("All projects", `SELECT id::text,name FROM projects WHERE team_id=$1 ORDER BY name`)
	if err != nil {
		return nil, err
	}
	servers, err := choices("All servers", `SELECT id::text,name FROM servers WHERE team_id=$1 AND deleted_at IS NULL ORDER BY name`)
	if err != nil {
		return nil, err
	}
	if list, ok := servers.([]inertia.Props); ok {
		slices.SortStableFunc(list[1:], func(a, b inertia.Props) int {
			return phpvalue.Compare(a.Get("label").(string), b.Get("label").(string))
		})
	}
	sources, err := choices("All sources", `SELECT DISTINCT git_type,git_type FROM application_deployment_queues q WHERE `+teamDeployments+` AND git_type IS NOT NULL ORDER BY git_type`)
	if err != nil {
		return nil, err
	}
	if list, ok := sources.([]inertia.Props); ok {
		for i := range list[1:] {
			value := list[i+1].Get("value").(string)
			list[i+1] = option(value, apiwrite.Headline(value))
		}
	}
	var statuses []inertia.Props
	for _, value := range []string{"queued", "in_progress", "finished", "failed", "cancelled-by-user", "skipped"} {
		statuses = append(statuses, option(value, apiwrite.Headline(value)))
	}

	where, args := teamDeployments, []any{c.Team.ID}
	add := func(condition string, value any) {
		args = append(args, value)
		where += " AND " + strings.ReplaceAll(condition, "$?", "$"+strconv.Itoa(len(args)))
	}
	if text := phpvalue.Trim(search); text != "" {
		add(`(q.application_name ILIKE $? OR q.server_name ILIKE $? OR q.commit ILIKE $? OR q.commit_message ILIKE $?)`, "%"+text+"%")
	}
	if project != "all" {
		add(`q.application_id IN (SELECT a.id::text FROM applications a JOIN environments e ON e.id=a.environment_id WHERE e.project_id=$?)`, apiwrite.Int(project))
	}
	if server != "all" {
		add(`q.server_id=$?::bigint`, apiwrite.Int(server))
	}
	if source != "all" {
		add(`q.git_type=$?`, source)
	}
	if status != "all" {
		add(`q.status=$?`, status)
	}
	var total int64
	if err := c.App.DB.QueryRowContext(c, `SELECT count(*) FROM application_deployment_queues q WHERE `+where, args...).Scan(&total); err != nil {
		return nil, err
	}
	page, err := strconv.ParseInt(phpvalue.Trim(c.Input.String("page")), 10, 64)
	if err != nil || page < 1 {
		page = 1
	}
	now, data := c.App.Now(), []inertia.Props{}
	err = webshell.Rows(c, `SELECT q.deployment_uuid,q.deployment_url,q.application_name,q.pull_request_id,q.server_name,q.status,q.scan_gate_result,q.created_at,
 COALESCE(p.name,''),COALESCE(e.name,'') FROM application_deployment_queues q
 LEFT JOIN applications a ON a.id::text=q.application_id AND a.deleted_at IS NULL LEFT JOIN environments e ON e.id=a.environment_id LEFT JOIN projects p ON p.id=e.project_id
 WHERE `+where+` ORDER BY q.id DESC LIMIT `+strconv.FormatInt(perPage, 10)+` OFFSET `+strconv.FormatInt((page-1)*perPage, 10), func(rows *sql.Rows) error {
		var uuid, status, projectName, environment string
		var link, application, host *string
		var request int64
		var gate []byte
		var created sql.NullTime
		if err := rows.Scan(&uuid, &link, &application, &request, &host, &status, &gate, &created, &projectName, &environment); err != nil {
			return err
		}
		label, kind := deploymentStatus(status, gate)
		data = append(data, inertia.P("uuid", uuid, "url", link, "applicationName", application, "pullRequestId", nonZero(request),
			"environmentPath", parents(" / ", projectName, environment), "serverName", host, "status", label, "statusType", kind,
			"spinning", status == "in_progress", "createdAtTitle", dayDateTime(created), "createdAtHuman", ago(created, now)))
		return nil
	}, args...)
	if err != nil {
		return nil, err
	}
	from, to := int64(0), int64(0)
	if len(data) > 0 {
		from = (page-1)*perPage + 1
		to = from + int64(len(data)) - 1
	}
	return c.Render("Deployments/Index", inertia.P("title", "Deployments | Coolify",
		"filters", inertia.P("search", search, "project", project, "server", server, "source", source, "status", status, "perPage", perPage),
		"projectOptions", projects, "serverOptions", servers, "sourceOptions", sources, "statusOptions", filterOptions("All statuses", statuses),
		"deployments", inertia.P("data", data, "from", from, "to", to, "total", total, "currentPage", page, "lastPage", max(1, (total+perPage-1)/perPage))))
}

func nonZero(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}
