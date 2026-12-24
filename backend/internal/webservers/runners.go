package webservers

import (
	"database/sql"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/apiwriteapps"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/webauth"
)

// canBuild is Server::canBuildApplications().
func (s *Server) canBuild() bool { return s.Role != "deployment" }

// runnerApp is a GitHub App that can have runners.
type runnerApp struct {
	id                             int64
	uuid, name, organization, page string
	missing                        []string
	systemWide                     bool
}

// runnerApps is SaveGithubRunnerConfig::githubApps().
func (s *Server) runnerApps(c *webauth.Context) ([]runnerApp, error) {
	apps := []runnerApp{}
	return apps, each(c, `SELECT id,uuid,name,organization,html_url,COALESCE(organization_self_hosted_runners,''),COALESCE(actions,''),webhook_events,is_system_wide
 FROM github_apps WHERE team_id=$1 AND app_id IS NOT NULL AND installation_id IS NOT NULL AND organization IS NOT NULL AND organization<>'' ORDER BY name`,
		func(rows *sql.Rows) error {
			var a runnerApp
			var runners, actions string
			var events []byte
			if err := rows.Scan(&a.id, &a.uuid, &a.name, &a.organization, &a.page, &runners, &actions, &events, &a.systemWide); err != nil {
				return err
			}
			a.missing = missingForRunners(a.organization, runners, actions, events)
			apps = append(apps, a)
			return nil
		}, s.TeamID)
}

// missingForRunners is GithubApp::missingRunnerRequirements().
func missingForRunners(organization, runners, actions string, events []byte) []string {
	missing := []string{}
	if strings.TrimSpace(organization) == "" {
		missing = append(missing, "An organization (runners are registered at organization level)")
	}
	if runners != "write" {
		missing = append(missing, `Organization permission "Self-hosted runners": write`)
	}
	if actions != "read" && actions != "write" {
		missing = append(missing, `Repository permission "Actions": read`)
	}
	value, _ := apiwrite.Decode(events)
	list, _ := value.([]any)
	if !slices.Contains(list, any("workflow_job")) {
		missing = append(missing, `Webhook event "Workflow job"`)
	}
	return missing
}

func (a runnerApp) permissionsURL() string {
	return gitsource.SettingsURL(a.page, a.organization, apiwriteapps.Kebab(a.name)) + "/permissions"
}

const runnerImage = "ghcr.io/actions/actions-runner:latest"

// runnerDefaults are SaveGithubRunnerConfig::DEFAULTS.
func runnerDefaults() *apiwrite.Map {
	return apiwrite.M("githubAppId", nil, "labels", "coolify", "maxRunners", 2, "dockerMode", "none", "runnerImage", nil, "cpuLimit", nil, "memoryLimit", nil,
		"capacityWaitTimeout", 60, "idleTimeout", 10, "jobTimeout", 360, "isDedicated", false, "allowPullRequests", false)
}

// runnerColumns are the columns of the form fields.
var runnerColumns = map[string]string{"githubAppId": "github_app_id", "maxRunners": "max_runners", "dockerMode": "docker_mode", "runnerImage": "runner_image",
	"cpuLimit": "cpu_limit", "memoryLimit": "memory_limit", "capacityWaitTimeout": "capacity_wait_timeout", "idleTimeout": "idle_timeout",
	"jobTimeout": "job_timeout", "isDedicated": "is_dedicated", "allowPullRequests": "allow_pull_requests"}

func (s *Server) runnerConfig(c *webauth.Context) (config *apiwrite.Record, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		config, err = loadRunnerConfig(u, s.ID)
		return err
	})
	return config, err
}

func loadRunnerConfig(u *apiwrite.Unit, server int64) (*apiwrite.Record, error) {
	return u.Load("github_runner_config", "server_id=$1", server)
}

// runnerValues is SaveGithubRunnerConfig::values().
func runnerValues(config *apiwrite.Record, apps []runnerApp) *apiwrite.Map {
	values := runnerDefaults()
	if config == nil {
		if len(apps) > 0 {
			values.Set("githubAppId", apps[max(0, slices.IndexFunc(apps, func(a runnerApp) bool { return len(a.missing) == 0 }))].id)
		}
		return values
	}
	for field, column := range runnerColumns {
		values.Set(field, config.Get(column))
	}
	var labels []string
	list, _ := config.Get("labels").([]any)
	for _, label := range list {
		labels = append(labels, apiwrite.String(label))
	}
	values.Set("labels", strings.Join(labels, ", "))
	return values
}

// Runners is ServerGithubRunnersController::show().
func Runners(c *webauth.Context) (*webauth.Response, error) { return runnersPage(c, nil, nil) }

func runnersPage(c *webauth.Context, form, errors inertia.Props) (*webauth.Response, error) {
	s, response, err := findOrList(c)
	if s == nil {
		return response, err
	}
	link := func(name string) string { return c.Path(name, "server_uuid", s.UUID) }
	if s.IsLocalhost() {
		return c.Redirect(link("server.show")), nil
	}
	config, err := s.runnerConfig(c)
	if err != nil {
		return nil, err
	}
	apps, err := s.runnerApps(c)
	if err != nil {
		return nil, err
	}
	options := []inertia.Props{}
	for _, a := range apps {
		options = append(options, inertia.P("value", a.id, "label", a.name+" ("+a.organization+")", "missing", a.missing,
			"links", inertia.P("github", a.permissionsURL(), "permissions", c.Path("source.github.permissions", "github_app_uuid", a.uuid))))
	}
	if form == nil {
		form = props(apiwrite.Input{Map: runnerValues(config, apps)})
	}
	enabled := config != nil && apiwrite.Bool(config.Get("is_enabled"))
	var history any
	if enabled && s.canBuild() {
		size := any(runnersPerPage)
		if asked := c.Query("runnersPerPage"); asked != "" {
			size = asked
		}
		if history, err = s.runnerHistory(c, apiwrite.M("perPage", size)); err != nil {
			return nil, err
		}
	}
	image := runnerImage
	if own := os.Getenv("GITHUB_RUNNER_IMAGE"); own != "" {
		image = own
	}
	route := func(name string) string { return link("server.github-runners." + name) }
	return Render(c, s, "server.github-runners", "Server/GithubRunners", withErrors(inertia.P(
		"title", title(s, "GitHub Runners"), "canUpdate", s.Admin(c), "canBuild", s.canBuild(), "isBuildServer", s.IsBuild(), "enabled", enabled, "apps", options,
		"form", form, "runnerImagePlaceholder", image, "sysboxVersion", sysboxVersion, "executions", history,
		"urls", inertia.P("general", link("server.show"), "save", route("save"), "toggle", route("toggle"), "executions", route("executions"),
			"cancel", route("cancel"), "sysbox", route("sysbox"), "sysboxInstall", route("sysbox.install"))), errors))
}

const runnersPerPage = 25

var runnerFilters = map[string][]string{"active": activeRunner, "completed": {"completed"}, "failed": {"failed", "timed_out"}, "cancelled": {"cancelled"}}

var activeRunner = []string{"queued", "provisioning", "idle", "running"}

// runnersOf limits the runners e to those of the server $1, and to the jobs of its GitHub App that wait for a runner.
const runnersOf = `(e.server_id=$1 OR e.server_id IS NULL AND e.status='queued' AND e.github_app_id=(SELECT github_app_id FROM github_runner_configs WHERE server_id=$1 ORDER BY id LIMIT 1))`

// runnerHistory is executionPage(): one page of the runners. A page after the last one shows the last page.
func (s *Server) runnerHistory(c *webauth.Context, in *apiwrite.Map) (inertia.Props, error) {
	search, _ := in.Get("search").(string)
	status, _ := in.Get("status").(string)
	states := runnerFilters[status]
	if states == nil {
		status, states = "all", []string{}
	}
	number := func(name string, standard int64) int64 {
		switch value := in.Get(name).(type) {
		case nil, []any, *apiwrite.Map:
			return standard
		default:
			return apiwrite.Int(value)
		}
	}
	size := max(1, min(100, number("perPage", runnersPerPage)))
	page := max(1, number("page", 1))
	term := apiwrite.Trim(search)
	pattern := ""
	if term != "" {
		pattern = "%" + strings.NewReplacer("%", `\%`, "_", `\_`, `\`, `\\`).Replace(apiwrite.Lower(term)) + "%"
	}
	const where = runnersOf + ` AND (cardinality($2::text[])=0 OR e.status=ANY($2)) AND ($3='' OR LOWER(e.repository_full_name) LIKE $3 ESCAPE '\'
 OR LOWER(e.workflow_name) LIKE $3 ESCAPE '\' OR LOWER(e.job_name) LIKE $3 ESCAPE '\')`
	var total, all int64
	if err := c.App.DB.QueryRowContext(c, `SELECT COUNT(*) FILTER (WHERE `+where+`),COUNT(*) FROM github_runner_executions e WHERE `+runnersOf, s.ID, states, pattern).Scan(&total, &all); err != nil {
		return nil, err
	}
	last := max(1, (total+size-1)/size)
	page = min(page, last)
	rows := []inertia.Props{}
	now := c.App.Now()
	err := each(c, `SELECT e.id,e.uuid,e.status,COALESCE(e.conclusion,''),e.repository_full_name,COALESCE(e.workflow_name,''),COALESCE(e.job_name,''),e.created_at,
 e.started_at,e.completed_at,COALESCE(e.error_message,''),COALESCE(e.workflow_job_html_url,'') FROM github_runner_executions e WHERE `+where+` ORDER BY e.id DESC LIMIT $4 OFFSET $5`,
		func(result *sql.Rows) error {
			var r runner
			if err := result.Scan(&r.id, &r.uuid, &r.status, &r.conclusion, &r.repository, &r.workflow, &r.job, &r.created, &r.started, &r.completed, &r.problem, &r.url); err != nil {
				return err
			}
			rows = append(rows, r.row(now))
			return nil
		}, s.ID, states, pattern, size, (page-1)*size)
	if err != nil {
		return nil, err
	}
	var from, to int64
	if len(rows) > 0 {
		from = (page-1)*size + 1
		to = from + int64(len(rows)) - 1
	}
	return inertia.P("rows", rows, "search", search, "status", status, "page", page, "perPage", size, "lastPage", last, "from", from, "to", to, "total", total,
		"hasAnyRunner", all > 0), nil
}

type runner struct {
	id                                      int64
	uuid, status, conclusion, workflow, job string
	problem, url                            string
	repository                              *string
	created                                 time.Time
	started, completed                      sql.NullTime
}

func joined(separator string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" || part == "0" }), separator)
}

// row is executionRows().
func (r runner) row(now time.Time) inertia.Props {
	label := strings.ToUpper(r.status[:1]) + r.status[1:]
	switch r.status {
	case "idle":
		label = "Waiting for job"
	case "timed_out":
		label = "Timed out"
	}
	tone := "warning"
	switch {
	case r.status == "completed" && r.conclusion == "success":
		tone = "success"
	case r.status == "completed", r.status == "cancelled":
		tone = "neutral"
	case r.status == "failed", r.status == "timed_out":
		tone = "error"
	}
	repository, ran, page := "Unknown repository", "", any(nil)
	if r.repository != nil {
		repository = *r.repository
	}
	if r.started.Valid {
		end := now
		if r.completed.Valid {
			end = r.completed.Time
		}
		ran = "ran " + strings.TrimSuffix(strings.TrimSuffix(phptime.Ago(r.started.Time, end), " ago"), " from now")
	}
	if url := apiwrite.Trim(r.url); strings.HasPrefix(url, "https://") {
		page = url
	}
	return inertia.P("id", r.id, "uuid", r.uuid, "statusLabel", label, "statusType", tone, "repository", repository, "job", joined(" / ", r.workflow, r.job),
		"createdAt", r.created.Format("2006-01-02T15:04:05-07:00"), "createdTitle", r.created.Format("Mon, Jan 2, 2006 3:04 PM"), "createdAgo", phptime.Ago(r.created, now),
		"details", joined(" · ", ran, r.conclusion, r.problem), "url", page, "active", slices.Contains(activeRunner, r.status))
}

// RunnersExecutions is ServerGithubRunnersController::executions().
func RunnersExecutions(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	history, err := s.runnerHistory(c, c.Form().Map)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("executions", history))
}
