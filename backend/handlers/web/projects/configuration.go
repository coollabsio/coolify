package projects

import (
	"cmp"
	"database/sql"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/configlinks"
	"app/internal/export"
	"app/internal/inertia"
	"app/internal/newresource"
	"app/internal/notify"
	"app/internal/phptime"
	"app/internal/places"
	"app/internal/projectconfig"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

const configRoute = "project.environment.configuration."

// callFor is a call with the rights of the user in the team, which can be another one than the current team.
func callFor(c *webauth.Context, u *apiwrite.Unit, team int64) (*apiwrite.Call, error) {
	call := newresource.Call(c, u)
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

func administered(c *webauth.Context) (*places.Place, error) {
	p, err := places.Find(c, true)
	if err == nil && !p.Admin(c) {
		err = &webauth.Abort{Status: http.StatusForbidden, Message: "Only a team admin can do this."}
	}
	return p, err
}

// configLink is a request of a team admin for the link of an environment.
type configLink struct {
	c    *webauth.Context
	at   *places.Place
	call *apiwrite.Call
	link *projectconfig.Link
}

func openLink(c *webauth.Context, u *apiwrite.Unit, p *places.Place) (*configLink, error) {
	record, err := models.Load[models.EnvironmentConfigLink](u.Ctx, "environment_id=$1", p.Environment.ID)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return nil, webauth.NotFound
	}
	e := &configLink{c: c, at: p}
	if e.call, err = callFor(c, u, p.Team); err != nil {
		return nil, err
	}
	e.link, err = projectconfig.LinkOf(u, record)
	return e, err
}

func (e *configLink) revision() (*models.EnvironmentConfigRevision, error) {
	revision, err := models.Load[models.EnvironmentConfigRevision](e.call.Ctx, "link_id=$1 AND uuid=$2", e.link.ID, e.c.Params["revision_uuid"])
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
		return inertia.P("toast", webshell.Toast("success", success)), nil
	}
	if places.IsMissing(err) {
		return nil, err
	}
	text, err := places.ErrorMessage(c, err)
	return inertia.P("toast", webshell.Toast("error", text)), err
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

func WithLink(success string, change func(*configLink) error) webauth.Handler {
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

func SetAutoApply(e *configLink) error {
	return models.Update(e.call.Ctx, e.link.EnvironmentConfigLink, apiwrite.M("auto_apply", e.c.Form().Boolean("auto_apply", false)))
}

func Suspend(e *configLink) error {
	return configlinks.Suspend(e.call, e.link)
}

func Resume(e *configLink) error {
	_, err := configlinks.Resume(e.call, e.link)
	return err
}

func Disconnect(e *configLink) error {
	return e.link.Disconnect(e.call.Unit, e.call.P.UserID)
}

func Release(e *configLink) error {
	revision, err := e.revision()
	if err != nil {
		return err
	}
	return configlinks.Release(e.call, e.link, revision)
}

func RetryRevision(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, true)
	if err != nil {
		return nil, err
	}
	if !p.Allows("write") {
		return nil, webauth.Forbidden
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		e, err := openLink(c, u, p)
		if err != nil {
			return err
		}
		revision, err := e.revision()
		if err == nil {
			_, err = configlinks.Retry(e.call, e.link, revision)
		}
		return err
	})
	return answerToast(c, err, "Coolify plans the file again.")
}

// ApproveRevision applies a plan that waits for approval. delete_data names removed resources whose data goes too.
func ApproveRevision(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, true)
	if err != nil {
		return nil, err
	}
	if !p.Allows("delete") {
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
		if revision.Status != projectconfig.WaitingApproval {
			return webshell.PlainText("This plan does not wait for approval.")
		}
		removed, keys := configlinks.Removed(revision), []any{}
		for _, value := range listOf(in.Get("delete_data")) {
			if key, ok := value.(string); ok && slices.Contains(removed, key) {
				keys = append(keys, key)
			}
		}
		return configlinks.Approve(e.call, revision, keys)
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

func ExportConfiguration(c *webauth.Context) (*webauth.Response, error) {
	p, err := administered(c)
	if err != nil {
		return nil, err
	}
	var out []byte
	err = c.Write(func(u *apiwrite.Unit) error {
		call, err := callFor(c, u, p.Team)
		if err != nil {
			return err
		}
		file, err := export.NewReader(u.Ctx, u.Tx, u.Crypt, config.Get().Paths.Root).File(p.Environment.ID, call.P)
		if err != nil {
			return err
		}
		out, err = export.Text(file)
		return err
	})
	if err != nil {
		return nil, err
	}
	return webauth.Download("application/json", "attachment; filename=coolify.json", -1, func(w io.Writer) error {
		_, err := w.Write(out)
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
func connectData(c *webauth.Context, call *apiwrite.Call, p *places.Place) (apiwrite.Input, error) {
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
	data.Set("project", p.Project.Name)
	data.Set("environment", p.Environment.Name)
	data.Set("mode", "git")
	return data, nil
}

func PreviewConnect(c *webauth.Context) (*webauth.Response, error) {
	p, err := administered(c)
	if err != nil {
		return nil, err
	}
	return planAnswer(c, func(u *apiwrite.Unit) (*projectconfig.Plan, string, error) {
		call, err := callFor(c, u, p.Team)
		if err != nil {
			return nil, "", err
		}
		data, err := connectData(c, call, p)
		if err != nil {
			return nil, "", err
		}
		link, err := projectconfig.UnsavedGitLink(call, p.Environment.ID, data)
		if err != nil {
			return nil, "", err
		}
		return planOf(call, link)
	})
}

func ConnectRepository(c *webauth.Context) (*webauth.Response, error) {
	p, err := administered(c)
	if err != nil {
		return nil, err
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		call, err := callFor(c, u, p.Team)
		if err != nil {
			return err
		}
		data, err := connectData(c, call, p)
		if err != nil {
			return err
		}
		record, err := configlinks.Create(call, data)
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
	servers, err := models.ListOwnedRecords[models.Server](call.Unit, call.P.TeamID, "name", "true")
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
		networks, err := newresource.Networks(call.Unit, server.ID())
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

func PreviewConfigServer(c *webauth.Context) (*webauth.Response, error) {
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
		if err := configlinks.PlaceOn(e.call, e.link, data); err != nil {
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

func ChangeConfigServer(c *webauth.Context) (*webauth.Response, error) {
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
		newest, err := models.List[models.EnvironmentConfigRevision](u.Ctx, "id DESC", "link_id=$1", e.link.ID)
		if err != nil {
			return err
		}
		if len(newest) > 0 {
			latest = newest[0].UUID
		}
		data, err := e.serverData()
		if err != nil {
			return err
		}
		return configlinks.ChangeServer(e.call, e.link, data)
	})
	body, err := configToast(c, err, "Server changed. Coolify plans the file again. Resources that move wait for approval.")
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, body.With("latestRevision", latest))
}

func PreviewResume(c *webauth.Context) (*webauth.Response, error) {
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

func shortCommit(revision *models.EnvironmentConfigRevision) any {
	if revision.CommitSha == nil || !apiwrite.Bool(*revision.CommitSha) {
		return nil
	}
	commit := *revision.CommitSha
	return commit[:min(7, len(commit))]
}

func timeOf(at *time.Time) sql.NullTime {
	if at == nil {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: *at, Valid: true}
}

// secretOf is nil for a value that is missing or cannot be read.
func secretOf(u *apiwrite.Unit, secret *models.Secret) any {
	text, err := secret.Open(u.Crypt)
	if secret == nil || err != nil {
		return nil
	}
	return text
}

var revisionBadges = map[string]string{projectconfig.Applied: "success", projectconfig.Failed: "error", projectconfig.WaitingApproval: "warning"}

var revisionTriggers = map[string]string{"api": "API", "push": "Push", "link": "Link", "retry": "Retry"}

func Configuration(c *webauth.Context) (*webauth.Response, error) {
	p, err := places.Find(c, false)
	if err != nil {
		return nil, err
	}
	// A grant on one resource opens the environment only for navigation, and this page shows all its resources.
	if !p.Allows("read") {
		return nil, webauth.Forbidden
	}
	admin, now := p.Admin(c), c.App.Now()
	status, err := configStatus(c, p)
	if err != nil {
		return nil, err
	}
	plan := func(revision *models.EnvironmentConfigRevision) (view *apiwrite.Map, changes []any) {
		if view, _ = revision.Plan.Decode().(*apiwrite.Map); view == nil {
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
		call, err := callFor(c, u, p.Team)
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
		link, err := models.Load[models.EnvironmentConfigLink](u.Ctx, "environment_id=$1", p.Environment.ID)
		if err != nil {
			return err
		}
		if link == nil {
			if admin {
				sources, err = configSources(call)
			}
			return err
		}
		git = link.Mode == "git"
		if git == true && admin {
			settings, err := models.Load[models.InstanceSettings](u.Ctx, "id=0")
			if err != nil {
				return err
			}
			base, urls := strings.TrimRight(notify.BaseURL(settings), "/"), inertia.Props{}
			for _, provider := range []string{"github", "gitlab", "gitea", "bitbucket"} {
				urls = append(urls, inertia.Prop{Name: provider, Value: base + "/webhooks/source/" + provider + "/events/manual"})
			}
			webhook = inertia.P("webhook_secret", secretOf(u, link.WebhookSecret), "webhook_urls", urls)
		}
		if shown, err = linkProps(u, link, now); err != nil {
			return err
		}
		switch state := status.(inertia.Props).Get("state"); state {
		case "applying":
			polls = true
		case "waiting_first":
			created := timeOf(link.CreatedAt)
			polls = created.Valid && created.Time.After(now.Add(-5*time.Minute))
		}
		records, err := models.List[models.EnvironmentConfigRevision](u.Ctx, "id DESC LIMIT 20", "link_id=$1", link.ID)
		if err != nil {
			return err
		}
		for _, r := range records {
			view, changes := plan(r)
			state, count := r.Status, len(changes)
			hasFile := secretOf(u, r.FileContents) != nil
			groups := projectconfig.Groups(changes)
			if waiting == nil && state == projectconfig.WaitingApproval {
				waiting = inertia.P("uuid", r.UUID, "commit", shortCommit(r), "changeCount", count, "groups", groups)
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
				latest = inertia.P("uuid", r.UUID, "error", r.Error, "canRetry", hasFile, "missingRequired", required, "warnings", warnings)
			}
			trigger := r.Trigger
			if name := revisionTriggers[trigger]; name != "" {
				trigger = name
			}
			created := timeOf(r.CreatedAt)
			createdAt := ""
			if created.Valid {
				createdAt = created.Time.UTC().Format(time.DateTime)
			}
			revisions = append(revisions, inertia.P("uuid", r.UUID, "status", state, "statusLabel", strings.ToUpper(state[:1])+strings.ReplaceAll(state[1:], "_", " "),
				"statusType", cmp.Or(revisionBadges[state], "neutral"), "pulse", state == projectconfig.Applying || state == projectconfig.Planned, "commit", shortCommit(r),
				"changeCount", count, "trigger", trigger, "createdAt", createdAt, "createdAgo", phptime.AgoOrNil(created, now), "error", r.Error, "groups", groups,
				"canRelease", state == projectconfig.Applying && admin, "canRetry", state == projectconfig.Failed && hasFile && p.Allows("write")))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := places.Breadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	urls := inertia.Props{}
	for _, link := range [][2]string{{"export", "export"}, {"previewConnect", "connect.preview"}, {"connect", "connect"}, {"previewServer", "server.preview"}, {"changeServer", "server"},
		{"autoApply", "auto-apply"}, {"disconnect", "disconnect"}, {"suspend", "suspend"}, {"previewResume", "resume.preview"}, {"resume", "resume"}} {
		urls = append(urls, inertia.Prop{Name: link[0], Value: c.Path(configRoute+link[1], p.Params()...)})
	}
	for _, name := range []string{"approve", "release", "retry"} {
		urls = append(urls, inertia.Prop{Name: name, Value: c.Path(configRoute+name, append(p.Params(), "revision_uuid", "__revision__")...)})
	}
	return c.Render("Project/EnvironmentConfiguration", inertia.P("title", webshell.Limit(p.Environment.Name, 10)+" > Config as code | Coolify",
		"environment", inertia.P("uuid", p.Environment.UUID, "name", p.Environment.Name), "link", shown, "status", status, "polls", polls, "latest", latest, "waiting", waiting,
		"revisions", revisions, "isTeamAdmin", admin, "canApprove", p.Allows("delete"), "webhook", webhook, "connectServers", servers, "connectSources", sources,
		"urls", urls, "breadcrumbs", breadcrumbs))
}

func linkProps(u *apiwrite.Unit, link *models.EnvironmentConfigLink, now time.Time) (inertia.Props, error) {
	var server, applied any
	if id := link.ReadServerID; id != nil {
		reader, err := models.Load[models.Server](u.Ctx, "id=$1", id)
		if err != nil {
			return nil, err
		}
		if reader != nil {
			networks, err := newresource.Networks(u, *id)
			if err != nil {
				return nil, err
			}
			network := any(nil)
			if len(networks) > 1 && link.DestinationID != nil {
				kind := "standalone_docker"
				if link.DestinationType != nil && *link.DestinationType == `App\Models\SwarmDocker` {
					kind = "swarm_docker"
				}
				destination, err := u.Load(kind, "id=$1", *link.DestinationID)
				if err != nil {
					return nil, err
				}
				if destination != nil {
					network = destination.Get("network")
				}
			}
			server = inertia.P("name", reader.Name, "network", network)
		}
	}
	if id := link.LastAppliedRevisionID; id != nil {
		revision, err := models.Load[models.EnvironmentConfigRevision](u.Ctx, "id=$1", *id)
		if err != nil {
			return nil, err
		}
		if revision != nil {
			commit := shortCommit(revision)
			if commit == nil {
				commit = "from the API"
			}
			var since any
			if at := timeOf(revision.AppliedAt); at.Valid {
				since = phptime.Ago(at.Time, now)
			}
			applied = inertia.P("commit", commit, "ago", since)
		}
	}
	return inertia.P("isGit", link.Mode == "git", "isSuspended", link.SuspendedAt != nil, "repository", link.Repository, "branch", link.Branch,
		"filePath", link.FilePath, "server", server, "lastApplied", applied, "autoApply", link.AutoApply), nil
}
