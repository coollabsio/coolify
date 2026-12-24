package webdeployments

import (
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

const deploymentKind = "application_deployment_queue"

// option is one choice of a filter of the deployment history.
type option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type filterOptions struct {
	PullRequests []option `json:"pullRequestOptions"`
	Statuses     []option `json:"statusFilterOptions"`
	Sources      []option `json:"sourceFilterOptions"`
	Servers      []option `json:"serverFilterOptions"`
}

const sourceKey = `CASE WHEN pull_request_id>0 THEN 'pull-request' WHEN is_webhook THEN 'webhook' WHEN rollback THEN 'rollback' WHEN is_mcp THEN 'mcp' WHEN is_api THEN 'api' ELSE 'manual' END`

var (
	statusLabels = []option{{"finished", "Success"}, {"failed", "Failed"}, {"in_progress", "In progress"}, {"queued", "Queued"}, {"cancelled-by-user", "Cancelled"}, {"skipped", "Skipped"}}
	sourceLabels = []option{{"manual", "Manual"}, {"pull-request", "Pull requests"}, {"webhook", "Webhooks"}, {"api", "API"}, {"mcp", "MCP"}, {"rollback", "Rollbacks"}}
)

// loadFilters is LoadDeploymentHistoryFilters.
func loadFilters(u *apiwrite.Unit, app *resource, pullRequest string) (filterOptions, error) {
	out := filterOptions{PullRequests: []option{{"", "All deployments"}}, Statuses: []option{}, Sources: []option{}, Servers: []option{}}
	id := apiwrite.String(app.ID())
	texts := func(query string, args ...any) (list []string, err error) {
		err = each(u, query, func(rows *sql.Rows) error {
			var text sql.NullString
			if err := rows.Scan(&text); err != nil {
				return err
			}
			list = append(list, text.String)
			return nil
		}, args...)
		return list, err
	}
	numbers, err := texts(`SELECT n::text FROM (SELECT pull_request_id n FROM application_deployment_queues WHERE application_id=$1 AND pull_request_id>0
 UNION SELECT pull_request_id FROM application_previews WHERE application_id=$2 AND deleted_at IS NULL) p ORDER BY n DESC`, id, app.ID())
	if err != nil {
		return out, err
	}
	if pullRequest != "" && !slices.Contains(numbers, pullRequest) {
		numbers = append([]string{pullRequest}, numbers...)
	}
	for _, number := range numbers {
		out.PullRequests = append(out.PullRequests, option{number, "Pull request #" + number})
	}
	statuses, err := texts("SELECT DISTINCT status FROM application_deployment_queues WHERE application_id=$1", id)
	if err != nil {
		return out, err
	}
	for _, status := range statusLabels {
		if slices.Contains(statuses, status.Value) {
			out.Statuses = append(out.Statuses, option{"status:" + status.Value, status.Label})
		}
	}
	sources, err := texts("SELECT DISTINCT "+sourceKey+" FROM application_deployment_queues WHERE application_id=$1", id)
	if err != nil {
		return out, err
	}
	for _, source := range sourceLabels {
		if slices.Contains(sources, source.Value) {
			out.Sources = append(out.Sources, option{"source:" + source.Value, source.Label})
		}
	}
	return out, each(u, "SELECT DISTINCT server_id,server_name FROM application_deployment_queues WHERE application_id=$1 AND server_id IS NOT NULL ORDER BY server_name,server_id", func(rows *sql.Rows) error {
		var server int64
		var name sql.NullString
		if err := rows.Scan(&server, &name); err != nil {
			return err
		}
		value := "server:" + strconv.FormatInt(server, 10)
		if slices.ContainsFunc(out.Servers, func(o option) bool { return o.Value == value }) {
			return nil
		}
		if name.String == "" || name.String == "0" {
			name.String = fmt.Sprintf("Server #%d", server)
		}
		out.Servers = append(out.Servers, option{value, name.String})
		return nil
	}, id)
}

func each(u *apiwrite.Unit, query string, scan func(*sql.Rows) error, args ...any) error {
	rows, err := u.Tx.QueryContext(u.Ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// search holds what the user filters the history by.
type search struct {
	skip, take   int64
	pullRequest  string
	text         string
	filters      []string
	oldest       bool
	placeholders []any
}

func (s *search) arg(value any) string {
	s.placeholders = append(s.placeholders, value)
	return "$" + strconv.Itoa(len(s.placeholders))
}

var bySource = map[string]string{
	"pull-request": "pull_request_id>0",
	"webhook":      "pull_request_id<=0 AND is_webhook",
	"rollback":     "pull_request_id<=0 AND NOT is_webhook AND rollback",
	"api":          "pull_request_id<=0 AND NOT is_webhook AND NOT rollback AND is_api",
	"mcp":          "pull_request_id<=0 AND NOT is_webhook AND NOT rollback AND is_mcp",
	"manual":       "pull_request_id<=0 AND NOT is_webhook AND NOT rollback AND NOT is_api AND NOT is_mcp",
}

// where is the query of Application::deployments().
func (s *search) where(app int64) string {
	out := "application_id=" + s.arg(apiwrite.String(app))
	if s.pullRequest != "" && s.pullRequest != "0" {
		out += " AND pull_request_id=" + s.arg(apiwrite.Int(s.pullRequest))
	}
	if text := phpvalue.Trim(s.text); text != "" {
		like, lower := s.arg("%"+text+"%"), strings.ToLower(text)
		any := []string{}
		for _, column := range []string{"deployment_uuid", "commit", "commit_message", "server_name", "status"} {
			any = append(any, column+"::text ILIKE "+like)
		}
		if status := map[string]string{"success": deployqueue.Finished, "in progress": deployqueue.InProgress, "cancelled": deployqueue.Cancelled}[lower]; status != "" {
			any = append(any, "status="+s.arg(status))
		}
		if number, err := strconv.ParseFloat(text, 64); err == nil && int64(number) > 0 {
			any = append(any, "pull_request_id="+s.arg(int64(number))+"::bigint")
		}
		switch lower {
		case "pull request", "pull requests", "pr":
			any = append(any, "pull_request_id>0")
		case "webhook", "webhooks":
			any = append(any, "is_webhook")
		case "rollback", "rollbacks":
			any = append(any, "rollback")
		case "api", "mcp":
			any = append(any, "is_"+lower)
		case "manual":
			any = append(any, bySource["manual"])
		}
		out += " AND (" + strings.Join(any, " OR ") + ")"
	}
	statuses, sources, servers := []string{}, []string{}, []int64{}
	for _, filter := range s.filters {
		kind, value, _ := strings.Cut(filter, ":")
		switch kind {
		case "status":
			statuses = append(statuses, value)
		case "source":
			sources = append(sources, "("+bySource[value]+")")
		case "server":
			servers = append(servers, apiwrite.Int(value))
		}
	}
	if len(statuses) > 0 {
		out += " AND status=ANY(" + s.arg(statuses) + ")"
	}
	if len(sources) > 0 {
		out += " AND (" + strings.Join(sources, " OR ") + ")"
	}
	if len(servers) > 0 {
		out += " AND server_id=ANY(" + s.arg(servers) + ")"
	}
	return out
}

// page is historyPage(): one page of deployments. Users who can only view the application see it too, so it has no logs
// and no configuration.
func historyPage(c *webauth.Context, u *apiwrite.Unit, app *resource, s search) (inertia.Props, error) {
	where := s.where(app.ID())
	var count int64
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT count(*) FROM application_deployment_queues WHERE "+where, s.placeholders...).Scan(&count); err != nil {
		return nil, err
	}
	direction := "DESC"
	if s.oldest {
		direction = "ASC"
	}
	deployments, err := u.List(deploymentKind, fmt.Sprintf("created_at %s,id %s LIMIT %d OFFSET %d", direction, direction, s.take, s.skip), where, s.placeholders...)
	if err != nil {
		return nil, err
	}
	server, err := app.server(u)
	if err != nil {
		return nil, err
	}
	zone, err := timezone(u, server)
	if err != nil {
		return nil, err
	}
	source, err := gitApp(u, app.Record)
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, deployment := range deployments {
		rows = append(rows, historyRow(c, app, deployment, server, source, zone, u.Now()))
	}
	from := s.skip + 1
	if count == 0 {
		from = 0
	}
	return inertia.P("rows", rows, "total", count, "skip", s.skip, "take", s.take, "currentPage", s.skip/s.take+1, "lastPage", max(1, (count+s.take-1)/s.take),
		"from", from, "to", min(s.skip+int64(len(rows)), count)), nil
}

// gitApp is $application->source, or nil.
func gitApp(u *apiwrite.Unit, app *apiwrite.Record) (*apiwrite.Record, error) {
	for _, kind := range []string{"github_app", "gitlab_app", "gitea_app"} {
		if app.Raw("source_id") == nil || app.Text("source_type") != apiwrite.ModelOf(kind).Class {
			continue
		}
		found, err := u.List(kind, "id", "id=$1", app.Raw("source_id"))
		if err != nil || len(found) == 0 {
			return nil, err
		}
		return found[0], nil
	}
	return nil, nil
}

var commitSHA = regexp.MustCompile(`(?i)^[0-9a-f]{4,64}\n?$`)

func timeOf(rec *apiwrite.Record, field string) (time.Time, bool) {
	switch value := rec.Raw(field).(type) {
	case time.Time:
		return value.UTC(), true
	case string:
		return phptime.Parse(value)
	}
	return time.Time{}, false
}

func historyRow(c *webauth.Context, app *resource, d, server, source *apiwrite.Record, zone string, now time.Time) inertia.Props {
	status := d.Text("status")
	label, kind := statusView(status)
	switch status {
	case deployqueue.Finished:
		label = "Success"
	case deployqueue.Cancelled:
		label = "Cancelled"
	}
	pr := apiwrite.Int(d.Raw("pull_request_id"))
	number := strconv.FormatInt(pr, 10)
	is := func(field string) bool { return apiwrite.Bool(d.Get(field)) }
	key, from := "manual", "Manual"
	switch {
	case is("rollback"):
		key, from = "rollback", "Rollback"
	case is("is_mcp"):
		key, from = "mcp", "MCP"
	case is("is_api"):
		key, from = "api", "API"
	}
	switch {
	case is("is_webhook") && pr > 0:
		key, from = "pull-request", "Webhook · PR #"+number
	case is("is_webhook"):
		key, from = "webhook", "Webhook"
	case pr > 0:
		key, from = "pull-request", "Pull request #"+number
	}
	created, _ := timeOf(d, "created_at")
	duration := "-"
	if finished, ok := timeOf(d, "finished_at"); ok {
		duration = phptime.Duration(created, finished)
	}
	switch status {
	case deployqueue.Queued:
		duration = "Waiting"
	case deployqueue.InProgress:
		duration = phptime.Duration(created, now)
	}
	var serverID, commit, commitURL, message any
	if d.Raw("server_id") != nil {
		serverID = apiwrite.Int(d.Raw("server_id"))
	}
	name := d.Text("server_name")
	if name == "" || name == "0" {
		name = "-"
		if server != nil && server.Raw("name") != nil {
			name = server.Text("name")
		}
	}
	if sha := d.Text("commit"); sha != "" && sha != "0" {
		commit = sha[:min(7, len(sha))]
		if link := ""; commitSHA.MatchString(sha) {
			if link = gitsource.CommitURL(app.Record, source, sha); link != "" {
				commitURL = link
			}
		}
	}
	if text := d.Text("commit_message"); text != "" && text != "0" {
		message, _, _ = strings.Cut(text, "\n")
	}
	return inertia.P("uuid", d.Text("deployment_uuid"), "url", deploymentURL(c, app, d.Text("deployment_uuid")), "status", status, "statusLabel", label, "statusType", kind,
		"sourceLabel", from, "sourceKey", key, "serverId", serverID, "serverName", name, "duration", duration, "commit", commit, "commitUrl", commitURL, "commitMessage", message,
		"startedTitle", phptime.InServerZone(created, zone), "startedHuman", phptime.Ago(created, now), "startedShort", phptime.Short(created, now))
}

func deploymentURL(c *webauth.Context, app *resource, uuid string) string {
	return c.Path("project.application.deployment.show", app.Parameters("deployment_uuid", uuid)...)
}

// statusView is the badge of a deployment.
func statusView(status string) (label, kind string) {
	label = apiwrite.Headline(status)
	switch status {
	case deployqueue.Finished:
		kind = "success"
	case deployqueue.Failed:
		kind = "error"
	case deployqueue.InProgress:
		label, kind = "In progress", "warning"
	case deployqueue.Queued:
		kind = "warning"
	default:
		kind = "neutral"
	}
	return label, kind
}

// historyProps is the first page of the history with its filters, for the props of a page.
func historyProps(c *webauth.Context, u *apiwrite.Unit, app *resource, pullRequest string, take int64) (inertia.Props, error) {
	page, err := historyPage(c, u, app, search{take: take, pullRequest: pullRequest})
	if err != nil {
		return nil, err
	}
	options, err := loadFilters(u, app, pullRequest)
	if err != nil {
		return nil, err
	}
	var shown any
	if pullRequest != "" {
		shown = pullRequest
	}
	return append(page, inertia.P("pullRequestId", shown, "options", options)...), nil
}

// history is the poll and the filters of the deployment history.
func history(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
	app, err := byUUID(c, u, "application", c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	in, err := validate(c, apiwrite.F("skip", "nullable|integer|min:0"), apiwrite.F("take", "nullable|integer"), apiwrite.F("pull_request_id", "nullable|integer|min:1"),
		apiwrite.F("search", "nullable|string|max:255"), apiwrite.F("filters", "nullable|array"), apiwrite.F("filters.*", "string|max:255"), apiwrite.F("sort", "nullable|in:newest,oldest"))
	if err != nil {
		return nil, err
	}
	options, err := loadFilters(u, app, "")
	if err != nil {
		return nil, err
	}
	s := search{skip: apiwrite.Int(in.Get("skip")), take: 10, text: in.Text("search"), oldest: in.Get("sort") == "oldest"}
	if in.Get("take") != nil {
		s.take = max(1, min(100, apiwrite.Int(in.Get("take"))))
	}
	if in.Get("pull_request_id") != nil {
		s.pullRequest = in.Text("pull_request_id")
	}
	valid := slices.Concat(options.Statuses, options.Sources, options.Servers)
	for _, value := range listOf(in.Get("filters")) {
		filter := apiwrite.String(value)
		if slices.ContainsFunc(valid, func(o option) bool { return o.Value == filter }) && !slices.Contains(s.filters, filter) {
			s.filters = append(s.filters, filter)
		}
	}
	page, err := historyPage(c, u, app, s)
	if err != nil {
		return nil, err
	}
	return c.JSON(200, page)
}

// listOf are the values of a list or an object of the input.
func listOf(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case *apiwrite.Map:
		out := []any{}
		for _, key := range v.Keys() {
			out = append(out, v.Get(key))
		}
		return out
	}
	return nil
}
