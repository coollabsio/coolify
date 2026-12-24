package main

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiexport"
	"app/internal/apiwrite"
	"app/internal/apiwriteconf"
	"app/internal/inertia"
	"app/internal/notify"
	"app/internal/phptime"
	"app/internal/projectconfig"
	"app/internal/webauth"
)

func init() {
	pages = append(pages, func(app *webauth.App) {
		app.Handle("project.environment.configuration", configurationPage)
		app.Handle(configRoute+"export", exportConfiguration)
		app.Handle(configRoute+"connect.preview", previewConnect)
		app.Handle(configRoute+"connect", connectRepository)
		app.Handle(configRoute+"server.preview", previewConfigServer)
		app.Handle(configRoute+"server", changeConfigServer)
		app.Handle(configRoute+"auto-apply", withLink("", func(e *configLink) error {
			if err := e.link.Set("auto_apply", e.c.Form().Boolean("auto_apply", false)); err != nil {
				return err
			}
			return e.call.Save(e.link.Record)
		}))
		app.Handle(configRoute+"suspend", withLink("Link suspended. Settings can be edited in Coolify again.", func(e *configLink) error {
			return apiwriteconf.Suspend(e.call, e.link)
		}))
		app.Handle(configRoute+"resume", withLink("Link resumed. coolify.json manages this environment again.", func(e *configLink) error {
			_, err := apiwriteconf.Resume(e.call, e.link)
			return err
		}))
		app.Handle(configRoute+"disconnect", withLink("Disconnected. The resources stay and can be edited in Coolify.", func(e *configLink) error {
			return e.link.Disconnect(e.call.Unit, e.call.P.UserID)
		}))
		app.Handle(configRoute+"resume.preview", previewResume)
		app.Handle(configRoute+"approve", approveRevision)
		app.Handle(configRoute+"release", withLink("", func(e *configLink) error {
			revision, err := e.revision()
			if err != nil {
				return err
			}
			return apiwriteconf.Release(e.call, e.link, revision)
		}))
		app.Handle(configRoute+"retry", retryRevision)
	})
}

// plainSlashes is JSON_UNESCAPED_SLASHES for the output of apiwrite.Encode.
var plainSlashes = strings.NewReplacer(`\\`, `\\`, `\/`, "/")

const configRoute = "project.environment.configuration."

// callFor is a call with the rights of the user in the team, which can be another one than the current team.
func callFor(c *webauth.Context, u *apiwrite.Unit, team int64) (*apiwrite.Call, error) {
	call := callIn(c, u)
	if team == c.Team.ID {
		return call, nil
	}
	var role string
	var grants []byte
	if err := u.Tx.QueryRowContext(u.Ctx, `SELECT role,access FROM team_user WHERE team_id=$1 AND user_id=$2`, team, c.User.ID).Scan(&role, &grants); err != nil {
		return nil, err
	}
	call.P = access.Member(c.User.ID, team, role, grants)
	return call, nil
}

func (p *place) admin(c *webauth.Context) bool {
	team := c.User.TeamByID(p.team)
	return team != nil && team.Admin()
}

func administered(c *webauth.Context) (*place, error) {
	p, err := findPlace(c, true)
	if err == nil && !p.admin(c) {
		err = &webauth.Abort{Status: http.StatusForbidden, Message: "Only a team admin can do this."}
	}
	return p, err
}

// configLink is a request of a team admin for the link of an environment.
type configLink struct {
	c    *webauth.Context
	at   *place
	call *apiwrite.Call
	link *projectconfig.Link
}

func openLink(c *webauth.Context, u *apiwrite.Unit, p *place) (*configLink, error) {
	record, err := u.Load("environment_config_link", "environment_id=$1", p.environment.id)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return nil, webauth.NotFound
	}
	e := &configLink{c: c, at: p}
	if e.call, err = callFor(c, u, p.team); err != nil {
		return nil, err
	}
	e.link, err = projectconfig.LinkOf(u, record)
	return e, err
}

func (e *configLink) revision() (*apiwrite.Record, error) {
	revision, err := e.call.Load("environment_config_revision", "link_id=$1 AND uuid=$2", e.link.ID(), e.c.Params["revision_uuid"])
	if err == nil && revision == nil {
		err = webauth.Missing("EnvironmentConfigRevision")
	}
	return revision, err
}

// configToast answers with a toast, also for an error. Only a missing record is another answer.
func configToast(c *webauth.Context, err error, success string) (inertia.Props, error) {
	if err == nil {
		if success == "" {
			return nil, nil
		}
		return inertia.P("toast", toast("success", success)), nil
	}
	if isMissing(err) {
		return nil, err
	}
	text, err := messageOf(c, err)
	return inertia.P("toast", toast("error", text)), err
}

func answerToast(c *webauth.Context, err error, success string) (*webauth.Response, error) {
	body, err := configToast(c, err, success)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return c.JSON(http.StatusOK, []any{})
	}
	return c.JSON(http.StatusOK, body)
}

func withLink(success string, change func(*configLink) error) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		p, err := administered(c)
		if err != nil {
			return nil, err
		}
		err = c.Write(func(u *apiwrite.Unit) error {
			e, err := openLink(c, u, p)
			if err != nil {
				return err
			}
			return change(e)
		})
		return answerToast(c, err, success)
	}
}

func retryRevision(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, true)
	if err != nil {
		return nil, err
	}
	if !p.allows("write") {
		return nil, webauth.Forbidden
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		e, err := openLink(c, u, p)
		if err != nil {
			return err
		}
		revision, err := e.revision()
		if err == nil {
			_, err = apiwriteconf.Retry(e.call, e.link, revision)
		}
		return err
	})
	return answerToast(c, err, "Coolify plans the file again.")
}

// approveRevision applies a plan that waits for approval. delete_data names removed resources whose data goes too.
func approveRevision(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, true)
	if err != nil {
		return nil, err
	}
	if !p.allows("delete") {
		return nil, webauth.Forbidden
	}
	in := c.Form()
	password, _ := in.Get("password").(string)
	if err := c.EnsurePassword(password); err != nil {
		return nil, err
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		e, err := openLink(c, u, p)
		if err != nil {
			return err
		}
		revision, err := e.revision()
		if err != nil {
			return err
		}
		if revision.Raw("status") != projectconfig.WaitingApproval {
			return plainText("This plan does not wait for approval.")
		}
		removed, keys := apiwriteconf.Removed(revision), []any{}
		for _, value := range listOf(in.Get("delete_data")) {
			if key, ok := value.(string); ok && slices.Contains(removed, key) {
				keys = append(keys, key)
			}
		}
		return apiwriteconf.Approve(e.call, revision, keys)
	})
	return answerToast(c, err, "Plan approved. Coolify applies it now.")
}

// listOf is array_values((array) $value).
func listOf(value any) []any {
	switch v := value.(type) {
	case nil:
		return nil
	case []any:
		return v
	case *apiwrite.Map:
		out := []any{}
		for _, key := range v.Keys() {
			out = append(out, v.Get(key))
		}
		return out
	}
	return []any{value}
}

func exportConfiguration(c *webauth.Context) (*webauth.Response, error) {
	p, err := administered(c)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = c.Write(func(u *apiwrite.Unit) error {
		call, err := callFor(c, u, p.team)
		if err != nil {
			return err
		}
		file, err := apiexport.NewReader(u.Ctx, u.Tx, u.Crypt, cmp.Or(os.Getenv("COOLIFY_ROOT"), "..")).File(p.environment.id, call.P)
		if err != nil {
			return err
		}
		if _, empty := file.Get("resources").(struct{}); empty {
			file.Set("resources", json.RawMessage("{}"))
		}
		raw, err := apiwrite.Encode(file)
		if err != nil {
			return err
		}
		return json.Indent(&out, []byte(plainSlashes.Replace(string(raw))), "", "    ")
	})
	if err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return webauth.Download("application/json", "attachment; filename=coolify.json", -1, func(w io.Writer) error {
		_, err := w.Write(out.Bytes())
		return err
	}), nil
}

// planAnswer shows a plan, or the error of the preview. An error that is not one of the plan is a toast.
func planAnswer(c *webauth.Context, preview func(*apiwrite.Unit) (*projectconfig.Plan, string, error)) (*webauth.Response, error) {
	var shown any
	err := c.Write(func(u *apiwrite.Unit) error {
		plan, commit, err := preview(u)
		if err != nil {
			return err
		}
		view, short := plan.View(), any(nil)
		if commit != "" {
			short = commit[:min(7, len(commit))]
		}
		changes, _ := view.Get("changes").([]any)
		shown = inertia.P("commit", short, "errors", view.Get("errors"), "warnings", view.Get("warnings"), "groups", projectconfig.Groups(changes))
		return nil
	})
	reason := any(nil)
	if err != nil {
		var invalid *webauth.Invalid
		var unread unreadFile
		text, known := projectconfig.Reason(err)
		switch {
		case errors.As(err, &invalid):
			text = invalid.Errors[0].Message
		case errors.As(err, &unread) && !known:
			log.Printf("web: %s: %v", c.Route.Name, err)
			text = "Coolify could not read coolify.json."
		case !known:
			return answerToast(c, err, "")
		}
		reason = text
	}
	return c.JSON(http.StatusOK, inertia.P("plan", shown, "error", reason))
}

// unreadFile is an error of ConfigLinkPreview, which does not show its text.
type unreadFile struct{ error }

func (e unreadFile) Unwrap() error { return e.error }

func planOf(call *apiwrite.Call, link *projectconfig.Link) (*projectconfig.Plan, string, error) {
	plan, commit, err := projectconfig.PlanLink(call, link)
	if err != nil {
		err = unreadFile{err}
	}
	return plan, commit, err
}

// connectData is EnvironmentConfigurationPage::connectData().
func connectData(c *webauth.Context, call *apiwrite.Call, p *place) (apiwrite.Input, error) {
	in, data := c.Form(), apiwrite.Input{Map: apiwrite.M()}
	text := func(name string) any {
		switch v := in.Get(name).(type) {
		case nil, []any, *apiwrite.Map:
			return nil
		default:
			return apiwrite.String(v)
		}
	}
	kind := apiwrite.String(text("source_type"))
	source := text("source_uuid")
	if kind == "public" {
		source = nil
	}
	file := strings.TrimLeft(apiwrite.Trim(apiwrite.String(text("file_path"))), "/")
	if !apiwrite.Bool(file) {
		file = "coolify.json"
	}
	for _, field := range []struct {
		name  string
		value any
	}{{"repository", apiwrite.Trim(apiwrite.String(text("repository")))}, {"branch", apiwrite.Trim(apiwrite.String(text("branch")))}, {"file_path", file},
		{"source_type", kind}, {"source_uuid", source}, {"destination_uuid", text("destination_uuid")}} {
		data.Set(field.name, field.value)
	}
	if errs := data.Validate(nil,
		apiwrite.F("repository", "required|string|max:500"),
		apiwrite.F("branch", "required", "string", apiwrite.RuleFunc(apiwrite.GitBranch)),
		apiwrite.F("file_path", append([]any{"required"}, projectconfig.FilePathRules[1:]...)...),
		apiwrite.F("source_type", "required|in:public,github_app,gitlab_app,gitea_app,deploy_key"),
		apiwrite.F("source_uuid", "required_unless:source_type,public|nullable|string"),
		apiwrite.F("destination_uuid", "required|string")); errs.Any() {
		return data, webauth.Errors(errs)
	}
	at, err := configDestination(call, data.Text("destination_uuid"), "Use a server of this team that you can place resources on.")
	if err != nil {
		return data, err
	}
	data.Set("server_uuid", at.server)
	data.Set("project", p.project.name)
	data.Set("environment", p.environment.name)
	data.Set("mode", "git")
	return data, nil
}

func previewConnect(c *webauth.Context) (*webauth.Response, error) {
	p, err := administered(c)
	if err != nil {
		return nil, err
	}
	return planAnswer(c, func(u *apiwrite.Unit) (*projectconfig.Plan, string, error) {
		call, err := callFor(c, u, p.team)
		if err != nil {
			return nil, "", err
		}
		data, err := connectData(c, call, p)
		if err != nil {
			return nil, "", err
		}
		environment, err := u.Load("environment", "id=$1", p.environment.id)
		if err != nil {
			return nil, "", err
		}
		link, err := projectconfig.UnsavedGitLink(call, environment, data)
		if err != nil {
			return nil, "", err
		}
		return planOf(call, link)
	})
}

func connectRepository(c *webauth.Context) (*webauth.Response, error) {
	p, err := administered(c)
	if err != nil {
		return nil, err
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		call, err := callFor(c, u, p.team)
		if err != nil {
			return err
		}
		data, err := connectData(c, call, p)
		if err != nil {
			return err
		}
		record, err := apiwriteconf.Link(call, data)
		if err != nil {
			return err
		}
		link, err := projectconfig.LinkOf(u, record)
		if err == nil {
			link.QueuePlan(u, "link")
		}
		return err
	})
	return answerToast(c, err, "Connected. Coolify reads the file now.")
}

// configServer is a destination that a link can use. The name has the network when the server has more than one.
type configServer struct{ uuid, server, name string }

func configServers(call *apiwrite.Call) ([]configServer, error) {
	servers, err := call.List("server", "name", "team_id=$1", call.P.TeamID)
	if err != nil {
		return nil, err
	}
	var out []configServer
	for _, server := range servers {
		if apiwrite.TransferredAway(server) {
			continue
		}
		if err := call.Authorize("placeResource", &apiwrite.Resource{Record: server}); apiwrite.IsDenied(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		networks, err := serverNetworks(call.Unit, server)
		if err != nil {
			return nil, err
		}
		for _, network := range networks {
			name := server.Text("name")
			if len(networks) > 1 {
				name += " (" + network.Text("network") + ")"
			}
			out = append(out, configServer{network.UUID(), server.UUID(), name})
		}
	}
	return out, nil
}

func configDestination(call *apiwrite.Call, uuid, refusal string) (configServer, error) {
	servers, err := configServers(call)
	if err != nil {
		return configServer{}, err
	}
	at := slices.IndexFunc(servers, func(s configServer) bool { return s.uuid == uuid })
	if at < 0 {
		return configServer{}, webauth.Fail("destination_uuid", refusal)
	}
	return servers[at], nil
}

func (e *configLink) serverData() (apiwrite.Input, error) {
	at, err := configDestination(e.call, e.c.Input.String("destination_uuid"), "Choose a server.")
	return apiwrite.Input{Map: apiwrite.M("server_uuid", at.server, "destination_uuid", at.uuid)}, err
}

func previewConfigServer(c *webauth.Context) (*webauth.Response, error) {
	p, err := administered(c)
	if err != nil {
		return nil, err
	}
	return planAnswer(c, func(u *apiwrite.Unit) (*projectconfig.Plan, string, error) {
		e, err := openLink(c, u, p)
		if err != nil {
			return nil, "", err
		}
		data, err := e.serverData()
		if err != nil {
			return nil, "", err
		}
		if err := apiwriteconf.PlaceOn(e.call, e.link, data); err != nil {
			return nil, "", err
		}
		if e.link.IsGit() {
			return planOf(e.call, e.link)
		}
		plan, err := e.latestPlan()
		if err == nil && plan == nil {
			err = projectconfig.Refused{Reason: "No file was applied yet."}
		}
		return plan, "", err
	})
}

// latestPlan plans the newest file again, without a new revision. It is nil without a file.
func (e *configLink) latestPlan() (*projectconfig.Plan, error) {
	raw, found, err := e.link.LatestFile(e.call.Unit)
	if err != nil || !found {
		return nil, err
	}
	environment, err := e.link.Resolve(e.call.Unit, raw)
	if err != nil {
		return nil, err
	}
	return projectconfig.ForActor(e.call, e.link).Plan(environment)
}

func changeConfigServer(c *webauth.Context) (*webauth.Response, error) {
	p, err := administered(c)
	if err != nil {
		return nil, err
	}
	var latest any
	err = c.Write(func(u *apiwrite.Unit) error {
		e, err := openLink(c, u, p)
		if err != nil {
			return err
		}
		newest, err := u.List("environment_config_revision", "id DESC", "link_id=$1", e.link.ID())
		if err != nil {
			return err
		}
		if len(newest) > 0 {
			latest = newest[0].UUID()
		}
		data, err := e.serverData()
		if err != nil {
			return err
		}
		return apiwriteconf.ChangeServer(e.call, e.link, data)
	})
	body, err := configToast(c, err, "Server changed. Coolify plans the file again. Resources that move wait for approval.")
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, body.With("latestRevision", latest))
}

func previewResume(c *webauth.Context) (*webauth.Response, error) {
	p, err := administered(c)
	if err != nil {
		return nil, err
	}
	groups := []any{}
	err = c.Write(func(u *apiwrite.Unit) error {
		e, err := openLink(c, u, p)
		if err != nil {
			return err
		}
		plan, err := e.latestPlan()
		if plan != nil && err == nil {
			changes, _ := plan.View().Get("changes").([]any)
			groups = projectconfig.Groups(changes)
		}
		return err
	})
	if err != nil {
		return answerToast(c, err, "")
	}
	return c.JSON(http.StatusOK, inertia.P("groups", groups))
}

// configSources are the Git Apps and keys that can read the repository of a new link.
func configSources(call *apiwrite.Call) (inertia.Props, error) {
	out := inertia.Props{}
	for _, source := range []struct {
		kind, where string
		more        *inertia.Prop
	}{
		{"github_app", "NOT is_public AND (team_id=$1 OR is_system_wide)", &inertia.Prop{Name: "type", Value: "github"}},
		{"gitlab_app", "NOT is_public AND access_token IS NOT NULL AND (team_id=$1 OR is_system_wide)", nil},
		{"gitea_app", "(team_id=$1 OR is_system_wide)", nil},
		// PHP adds the public key of a model without its private key.
		{"private_key", "team_id=$1", &inertia.Prop{Name: "public_key", Value: "Error loading private key"}},
	} {
		records, err := call.List(source.kind, "name", source.where, call.P.TeamID)
		if err != nil {
			return nil, err
		}
		items := []inertia.Props{}
		for _, record := range records {
			item := inertia.P("uuid", record.UUID(), "name", record.Get("name"))
			if source.more != nil {
				item = append(item, *source.more)
			}
			items = append(items, item)
		}
		name := source.kind
		if name == "private_key" {
			name = "deploy_key"
		}
		out = append(out, inertia.Prop{Name: name, Value: items})
	}
	return out, nil
}

func shortCommit(revision *apiwrite.Record) any {
	commit := revision.Text("commit_sha")
	if !apiwrite.Bool(commit) {
		return nil
	}
	return commit[:min(7, len(commit))]
}

func timeOf(record *apiwrite.Record, field string) sql.NullTime {
	at, err := time.Parse(time.DateTime, apiwrite.String(record.Raw(field)))
	return sql.NullTime{Time: at, Valid: err == nil}
}

var revisionBadges = map[string]string{projectconfig.Applied: "success", projectconfig.Failed: "error", projectconfig.WaitingApproval: "warning"}

var revisionTriggers = map[string]string{"api": "API", "push": "Push", "link": "Link", "retry": "Retry"}

func configurationPage(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, false)
	if err != nil {
		return nil, err
	}
	admin, now := p.admin(c), c.App.Now()
	status, err := configStatus(c, p.environment.id)
	if err != nil {
		return nil, err
	}
	plan := func(revision *apiwrite.Record) (view *apiwrite.Map, changes []any) {
		if view, _ = revision.Get("plan").(*apiwrite.Map); view == nil {
			view = apiwrite.M()
		}
		shown := view
		if !admin {
			shown = projectconfig.WithoutValues(view)
		}
		changes, _ = shown.Get("changes").([]any)
		return view, changes
	}
	var shown, webhook, latest, waiting, git any
	polls, revisions, servers, sources := false, []inertia.Props{}, []inertia.Props{}, inertia.Props{}
	err = c.Write(func(u *apiwrite.Unit) error {
		call, err := callFor(c, u, p.team)
		if err != nil {
			return err
		}
		if admin {
			found, err := configServers(call)
			if err != nil {
				return err
			}
			for _, s := range found {
				servers = append(servers, inertia.P("uuid", s.uuid, "server_uuid", s.server, "name", s.name))
			}
		}
		link, err := u.Load("environment_config_link", "environment_id=$1", p.environment.id)
		if err != nil {
			return err
		}
		if link == nil {
			if admin {
				sources, err = configSources(call)
			}
			return err
		}
		git = link.Raw("mode") == "git"
		if git == true && admin {
			settings, err := u.Load("instance_settings", "id=0")
			if err != nil {
				return err
			}
			base, urls := strings.TrimRight(notify.BaseURL(settings), "/"), inertia.Props{}
			for _, provider := range []string{"github", "gitlab", "gitea", "bitbucket"} {
				urls = append(urls, inertia.Prop{Name: provider, Value: base + "/webhooks/source/" + provider + "/events/manual"})
			}
			webhook = inertia.P("webhook_secret", link.Get("webhook_secret"), "webhook_urls", urls)
		}
		if shown, err = linkProps(u, link, now); err != nil {
			return err
		}
		switch state := status.(inertia.Props).Get("state"); state {
		case "applying":
			polls = true
		case "waiting_first":
			created := timeOf(link, "created_at")
			polls = created.Valid && created.Time.After(now.Add(-5*time.Minute))
		}
		records, err := u.List("environment_config_revision", "id DESC LIMIT 20", "link_id=$1", link.ID())
		if err != nil {
			return err
		}
		for _, r := range records {
			view, changes := plan(r)
			state, count := r.Text("status"), len(changes)
			groups := projectconfig.Groups(changes)
			if waiting == nil && state == projectconfig.WaitingApproval {
				waiting = inertia.P("uuid", r.UUID(), "commit", shortCommit(r), "changeCount", count, "groups", groups)
			}
			if latest == nil && state != projectconfig.Skipped && state != projectconfig.Superseded {
				required := view.Get("missing_required")
				if list, ok := required.([]any); required == nil || ok && len(list) == 0 {
					required = inertia.Props{}
				}
				warnings := []string{}
				for _, warning := range listOf(view.Get("warnings")) {
					warnings = append(warnings, strings.ReplaceAll(apiwrite.String(warning), " is not managed by coolify.json.", ""))
				}
				latest = inertia.P("uuid", r.UUID(), "error", r.Get("error"), "canRetry", r.Get("file_contents") != nil, "missingRequired", required, "warnings", warnings)
			}
			trigger := r.Get("trigger")
			if name := revisionTriggers[r.Text("trigger")]; name != "" {
				trigger = name
			}
			created := timeOf(r, "created_at")
			createdAt := ""
			if created.Valid {
				createdAt = created.Time.UTC().Format(time.DateTime)
			}
			revisions = append(revisions, inertia.P("uuid", r.UUID(), "status", state, "statusLabel", strings.ToUpper(state[:1])+strings.ReplaceAll(state[1:], "_", " "),
				"statusType", cmp.Or(revisionBadges[state], "neutral"), "pulse", state == projectconfig.Applying || state == projectconfig.Planned, "commit", shortCommit(r),
				"changeCount", count, "trigger", trigger, "createdAt", createdAt, "createdAgo", ago(created, now), "error", r.Get("error"), "groups", groups,
				"canRelease", state == projectconfig.Applying && admin, "canRetry", state == projectconfig.Failed && r.Get("file_contents") != nil && p.allows("write")))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := placeBreadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	urls := inertia.Props{}
	for _, link := range [][2]string{{"export", "export"}, {"previewConnect", "connect.preview"}, {"connect", "connect"}, {"previewServer", "server.preview"}, {"changeServer", "server"},
		{"autoApply", "auto-apply"}, {"disconnect", "disconnect"}, {"suspend", "suspend"}, {"previewResume", "resume.preview"}, {"resume", "resume"}} {
		urls = append(urls, inertia.Prop{Name: link[0], Value: c.Path(configRoute+link[1], p.params()...)})
	}
	for _, name := range []string{"approve", "release", "retry"} {
		urls = append(urls, inertia.Prop{Name: name, Value: c.Path(configRoute+name, append(p.params(), "revision_uuid", "__revision__")...)})
	}
	return c.Render("Project/EnvironmentConfiguration", inertia.P("title", limit(p.environment.name, 10)+" > Config as code | Coolify",
		"environment", inertia.P("uuid", p.environment.uuid, "name", p.environment.name), "link", shown, "status", status, "polls", polls, "latest", latest, "waiting", waiting,
		"revisions", revisions, "isTeamAdmin", admin, "canApprove", p.allows("delete"), "webhook", webhook, "connectServers", servers, "connectSources", sources,
		"urls", urls, "breadcrumbs", breadcrumbs))
}

func linkProps(u *apiwrite.Unit, link *apiwrite.Record, now time.Time) (inertia.Props, error) {
	var server, applied any
	if id := link.Raw("read_server_id"); id != nil {
		record, err := u.Load("server", "id=$1", id)
		if err != nil {
			return nil, err
		}
		if record != nil {
			networks, err := serverNetworks(u, record)
			if err != nil {
				return nil, err
			}
			network := any(nil)
			if len(networks) > 1 && link.Raw("destination_id") != nil {
				kind := "standalone_docker"
				if link.Raw("destination_type") == `App\Models\SwarmDocker` {
					kind = "swarm_docker"
				}
				destination, err := u.Load(kind, "id=$1", link.Raw("destination_id"))
				if err != nil {
					return nil, err
				}
				if destination != nil {
					network = destination.Get("network")
				}
			}
			server = inertia.P("name", record.Get("name"), "network", network)
		}
	}
	if id := link.Raw("last_applied_revision_id"); id != nil {
		revision, err := u.Load("environment_config_revision", "id=$1", id)
		if err != nil {
			return nil, err
		}
		if revision != nil {
			commit := shortCommit(revision)
			if commit == nil {
				commit = "from the API"
			}
			var since any
			if at := timeOf(revision, "applied_at"); at.Valid {
				since = phptime.Ago(at.Time, now)
			}
			applied = inertia.P("commit", commit, "ago", since)
		}
	}
	return inertia.P("isGit", link.Raw("mode") == "git", "isSuspended", link.Raw("suspended_at") != nil, "repository", link.Get("repository"), "branch", link.Get("branch"),
		"filePath", link.Get("file_path"), "server", server, "lastApplied", applied, "autoApply", link.Get("auto_apply") == true), nil
}
