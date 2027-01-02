package create

import (
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/configlinks"
	"app/internal/createapplication"
	"app/internal/inertia"
	"app/internal/loadcompose"
	"app/internal/newresource"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/projectconfig"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// scanTarget is the repository that a request of Smart Scan reads.
type scanTarget struct {
	c  *webauth.Context
	in apiwrite.Input
	*places.Place
}

func newScan(c *webauth.Context, more ...apiwrite.FieldRules) (*scanTarget, error) {
	p, err := creating(c)
	if err != nil {
		return nil, err
	}
	t := &scanTarget{c, c.Form(), p}
	rules := append([]apiwrite.FieldRules{apiwrite.F("flow", "required|string|in:public,private-gh-app,private-gitlab-app,private-deploy-key"), apiwrite.F("base_directory", "nullable|string|max:2048"),
		apiwrite.F("repository_url", "nullable|string|max:2048"), apiwrite.F("git_branch", "nullable|string|max:2048"), apiwrite.F("github_app_id", "nullable|integer"), apiwrite.F("gitlab_app_id", "nullable|integer"),
		apiwrite.F("owner", "nullable|string|max:255"), apiwrite.F("repository", "nullable|string|max:255"), apiwrite.F("private_key_id", "nullable|integer")}, more...)
	if errs := t.in.Validate(nil, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if t.in.Get("flow") != "private-deploy-key" {
		return t, nil
	}
	return t, c.Write(func(u *apiwrite.Unit) error {
		call := newresource.Call(c, u)
		if err := application.UseTeamCredentials(call); err != nil {
			return err
		}
		if key, err := teamKey(c, u, t.key()); key == nil || err != nil {
			return ignoreMissing(err)
		}
		return application.UseDeployKey(call, t.key())
	})
}

func ignoreMissing(err error) error {
	if places.IsMissing(err) {
		return nil
	}
	return err
}

func (t *scanTarget) key() int64 { return apiwrite.Int(t.in.Get("private_key_id")) }

func (t *scanTarget) base() string {
	if t.in.Get("base_directory") == nil {
		return "/"
	}
	return t.in.Text("base_directory")
}

func (t *scanTarget) destination() string { return textOf(t.in, "destination") }

// textOf is stringInput().
func textOf(in apiwrite.Input, name string) string {
	text, _ := in.Get(name).(string)
	return text
}

func teamKey(c *webauth.Context, u *apiwrite.Unit, id int64) (*models.PrivateKey, error) {
	key, err := models.FirstOwned[models.PrivateKey](u.Ctx, c.Team.ID, "id", "id=$2", id)
	if err == nil && key == nil {
		err = missingID("PrivateKey", id)
	}
	return key, err
}

// application is an application that is not saved, only to read its repository. kind and uuid name its private Git App or key as
// the source of a link.
func (t *scanTarget) application(u *apiwrite.Unit) (app *apiwrite.Record, kind string, uuid any, err error) {
	repository, branch := "", t.in.Text("git_branch")
	var sourceID, key *int64
	sourceKind := "github_app"
	kind = "public"
	switch t.in.Get("flow") {
	case "public":
		at, err := createapplication.PublicRepository(u, t.in.Text("repository_url"))
		if err != nil {
			return nil, "", nil, err
		}
		repository = at.Address
		if at.Github != nil {
			sourceID = &at.Github.ID
		}
	case "private-gh-app", "private-gitlab-app":
		provider := "github"
		repository = phpvalue.StrTrim(t.in.Text("repository"))
		if t.in.Get("flow") == "private-gitlab-app" {
			provider = "gitlab"
		} else {
			repository = phpvalue.StrTrim(t.in.Text("owner")) + "/" + repository
		}
		source, err := findSource(t.c, u, provider, apiwrite.Int(t.in.Get(provider+"_app_id")))
		if err != nil {
			return nil, "", nil, err
		}
		sourceKind = sourceKinds[provider]
		sourceID, kind, uuid = new(source.ID()), sourceKind, source.UUID()
	default:
		at, err := createapplication.KeyRepository(u, t.in.Text("repository_url"))
		if err != nil {
			return nil, "", nil, err
		}
		repository = at.Address
		if at.Github != nil {
			sourceID = &at.Github.ID
		}
		if branch == "" {
			branch = "main"
		}
		used, err := teamKey(t.c, u, t.key())
		if err != nil {
			return nil, "", nil, err
		}
		key, kind, uuid = &used.ID, "deploy_key", used.UUID
	}
	app = u.New("application")
	app.SetRaw("git_repository", repository)
	app.SetRaw("git_branch", branch)
	app.SetRaw("git_commit_sha", "HEAD")
	if sourceID != nil {
		app.SetRaw("source_type", apiwrite.ModelOf(sourceKind).Class)
		app.SetRaw("source_id", *sourceID)
	}
	if key != nil {
		app.SetRaw("private_key_id", *key)
	}
	return app, kind, uuid, nil
}

func Scan(c *webauth.Context) (*webauth.Response, error) {
	t, err := newScan(c)
	if err != nil {
		return nil, err
	}
	detection, err := t.detect()
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("detection", detection))
}

// skipped is a scan that did not start.
func skipped(name string, value any) inertia.Props { return inertia.P("skipped", true, name, value) }

var baseDirectoryRules = apiwrite.F("base_directory", "required", "string", `regex:~^/?(?:[a-zA-Z0-9_.-]+/)*[a-zA-Z0-9_.-]*$~`, `not_regex:~(^|/)\.\.?(/|$)~`)

func (t *scanTarget) detect() (any, error) {
	c := t.c
	var app *apiwrite.Record
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		app, _, _, err = t.application(u)
		return err
	})
	if err != nil {
		text, err := places.ErrorMessage(c, err)
		if err != nil {
			return nil, err
		}
		return skipped("toast", webshell.Toast("error", text)), nil
	}
	checked := apiwrite.Input{Map: apiwrite.M("branch", app.Raw("git_branch"), "base_directory", t.base())}
	if errs := checked.Validate(nil, apiwrite.F("branch", "required", apiwrite.RuleFunc(apiwrite.GitBranch)), baseDirectoryRules); errs.Any() {
		return skipped("errors", errs), nil
	}
	var server *serverstate.Server
	err = c.Write(func(u *apiwrite.Unit) error {
		at, err := findPlacement(newresource.Call(c, u), t.destination())
		if at != nil && err == nil {
			server, err = serverstate.Load(c, u.Tx, at.Server.ID)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if server == nil {
		return skipped("toast", webshell.Toast("error", "Destination not found.")), nil
	}
	if !server.Functional() {
		return skipped("toast", webshell.Toast("error", "The server is not validated or not reachable. Validate it first.")), nil
	}
	service := c.Acting()
	cache, err := service.Cache()
	if err != nil {
		return nil, err
	}
	redis, _ := cache.(remote.RedisCache)
	result, err := loadcompose.Scan(c, &loadcompose.Deps{DB: c.App.DB, Remote: service.Remote, HTTP: service.HTTP, Write: service, Cache: redis}, server, app, t.base())
	if err != nil {
		// The error can have the command with a Git token.
		log.Print("web: the scan of a repository failed")
		return detectionProps(loadcompose.Detection{}).With("failed", true).
			With("toast", webshell.Toast("error", "Smart Scan could not read the repository. Check the repository access and the branch.")), nil
	}
	return detectionProps(result), nil
}

func detectionProps(d loadcompose.Detection) inertia.Props {
	inBase := func(files []string) bool {
		return slices.ContainsFunc(files, func(file string) bool { return !strings.Contains(file, "/") })
	}
	var pack any
	switch {
	case inBase(d.ComposeFiles):
		pack = "dockercompose"
	case inBase(d.Dockerfiles):
		pack = "dockerfile"
	}
	list := func(files []string) []string { return append([]string{}, files...) }
	object := func(m *apiwrite.Map) any {
		out := map[string]any{}
		if m != nil {
			for _, key := range m.Keys() {
				value := m.Get(key)
				if variables, ok := value.(*apiwrite.Map); ok {
					props := inertia.Props{}
					for _, name := range variables.Keys() {
						props = append(props, inertia.Prop{Name: name, Value: variables.Get(name)})
					}
					value = props
				}
				out[key] = value
			}
		}
		return out
	}
	return inertia.P("failed", false, "dockerfiles", list(d.Dockerfiles), "dockerComposeFiles", list(d.ComposeFiles), "dockerfilePorts", object(d.Ports),
		"suggestedBuildPack", pack, "envFiles", object(d.EnvFiles), "configFile", d.ConfigFile)
}

var configFileRules = []apiwrite.FieldRules{apiwrite.F("config_file", "required|string|max:2048"), apiwrite.F("config_source", "required|string|in:template,file")}

// linkData is RepositoryConfigFile::linkData(): the repository of the form in the shape of a link.
func (t *scanTarget) linkData(u *apiwrite.Unit) (apiwrite.Input, error) {
	app, kind, uuid, err := t.application(u)
	if err != nil {
		return apiwrite.Input{}, err
	}
	directory := strings.Trim(t.base(), "/")
	if directory != "" {
		directory += "/"
	}
	return apiwrite.Input{Map: apiwrite.M("repository", app.Raw("git_repository"), "branch", app.Raw("git_branch"),
		"file_path", strings.TrimLeft(directory+t.in.Text("config_file"), "/"), "source_type", kind, "source_uuid", uuid)}, nil
}

// place adds the server and the destination of the page.
func (t *scanTarget) placed(u *apiwrite.Unit, data apiwrite.Input) error {
	at, err := findPlacement(newresource.Call(t.c, u), t.destination())
	if err != nil {
		return err
	}
	if at == nil {
		return webauth.Refusal("Destination not found.")
	}
	data.Set("server_uuid", at.Server.UUID)
	data.Set("destination_uuid", at.UUID())
	return nil
}

func (t *scanTarget) unsavedLink(u *apiwrite.Unit, data apiwrite.Input) (*projectconfig.Link, error) {
	if err := t.placed(u, data); err != nil {
		return nil, err
	}
	return projectconfig.UnsavedGitLink(newresource.Call(t.c, u), t.Environment.ID, data)
}

func PlanConfigFile(c *webauth.Context) (*webauth.Response, error) {
	t, err := newScan(c, configFileRules...)
	if err != nil {
		return nil, err
	}
	template, admin := t.in.Get("config_source") == "template", c.Team.Admin()
	var shown, reason any
	err = c.Write(func(u *apiwrite.Unit) error {
		data, err := t.linkData(u)
		if err != nil {
			return err
		}
		source := inertia.P("repository", data.Get("repository"), "branch", data.Get("branch"), "file_path", data.Get("file_path"))
		link, err := t.unsavedLink(u, data)
		if err != nil {
			return err
		}
		var plan *projectconfig.Plan
		commit := ""
		if template {
			planned, err := projectconfig.PlanTemplate(newresource.Call(c, u), link, "")
			if err != nil {
				return err
			}
			plan, commit = planned.Plan, planned.Commit
		} else if plan, commit, err = projectconfig.PlanLink(newresource.Call(c, u), link); err != nil {
			return err
		}
		view := plan.View()
		if !admin {
			view = projectconfig.WithoutValues(view)
		}
		changes, _ := view.Get("changes").([]any)
		shown = inertia.P("commit", commit, "link", source, "errors", view.Get("errors"), "groups", projectconfig.Groups(changes))
		return nil
	})
	if err != nil {
		if reason, err = planError(c, err); err != nil {
			return nil, err
		}
	}
	return c.JSON(http.StatusOK, inertia.P("plan", shown, "error", reason, "canCreate", template || admin, "canLink", admin))
}

// planError is RepositoryConfigFile::planErrorMessage().
func planError(c *webauth.Context, err error) (string, error) {
	var invalid *webauth.Invalid
	var abort *webauth.Abort
	var plain webauth.Refusal
	if _, ok := projectconfig.Reason(err); ok || errors.As(err, &invalid) || errors.As(err, &abort) || errors.As(err, &plain) {
		return places.ErrorMessage(c, err)
	}
	log.Printf("web: %s: %v", c.Route.Name, err)
	return "Coolify could not read coolify.json.", nil
}

func StoreFromConfigFile(c *webauth.Context) (*webauth.Response, error) {
	t, err := newScan(c, append(configFileRules[:2:2], apiwrite.F("commit", "nullable", "string", "regex:/^[0-9a-f]{40,64}$/"))...)
	if err != nil {
		return nil, err
	}
	location := c.RouteURL("project.environment.configuration", t.Params()...)
	err = c.Write(func(u *apiwrite.Unit) error {
		data, err := t.linkData(u)
		if err != nil {
			return err
		}
		if t.in.Get("config_source") != "template" {
			return t.link(u, data)
		}
		link, err := t.unsavedLink(u, data)
		if err != nil {
			return err
		}
		planned, err := projectconfig.PlanTemplate(newresource.Call(c, u), link, t.in.Text("commit"))
		if err != nil {
			return err
		}
		if len(planned.Plan.Errors) > 0 {
			return webauth.Refusal("The file has errors. Scan again to see them.")
		}
		created, err := planned.Create()
		if err != nil {
			return err
		}
		location = c.RouteURL("project.resource.index", t.Params()...)
		if len(created) == 1 && created[0].Model.Type == "application" {
			location = c.RouteURL("project.application.configuration", append(t.Params(), "application_uuid", created[0].UUID())...)
		}
		return nil
	})
	if err != nil {
		if text, ok := projectconfig.Reason(err); ok {
			err = webauth.Refusal(text)
		}
		return failedToast(c, err, nil)
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", location))
}

// link connects the environment to the file on the branch.
func (t *scanTarget) link(u *apiwrite.Unit, data apiwrite.Input) error {
	if !t.c.Team.Admin() {
		return &webauth.Abort{Status: http.StatusForbidden, Message: "Only a team admin can link coolify.json."}
	}
	if err := t.placed(u, data); err != nil {
		return err
	}
	data.Set("project", t.Project.Name)
	data.Set("environment", t.Environment.Name)
	data.Set("mode", "git")
	record, err := configlinks.Create(newresource.Call(t.c, u), data)
	if err != nil {
		return err
	}
	link, err := projectconfig.LinkOf(u, record)
	if err != nil {
		return err
	}
	link.QueuePlan(u, "link")
	return nil
}
