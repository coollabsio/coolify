package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sitearchive"
	"app/internal/webauth"
	"app/internal/websession"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.resource.create.public", checkPublic)
		app.Handle("project.resource.create.repositories", listRepositories)
		app.Handle("project.resource.create.branches", listBranches)
	})
}

// maxBranchLookups limits the splits of the path after /tree/, because each one costs a request to GitHub.
const maxBranchLookups = 10

func gitClient(c *webauth.Context) *gitsource.Client {
	service := c.Acting()
	client := gitsource.ForJob(service, service.HTTP, service.Remote.Cache)
	client.Now = c.App.Now
	return client
}

// publicURL is what a repository URL names without a request to the Git host.
type publicURL struct {
	host, repository, branch string
	// github is the public GitHub source. It is nil for another host.
	github *apiwrite.Record
}

func (p publicURL) isGithub() bool { return p.host == "github.com" }

// gitURL is a parsed Spatie\Url\Url.
type gitURL struct{ phpvalue.URL }

func parseGitURL(text string) (gitURL, error) {
	u, ok := phpvalue.ParseURL(text)
	if !ok {
		return gitURL{}, webshell.PlainText("The string `" + text + "` is no valid url.")
	}
	switch scheme := apiwrite.Lower(u.Scheme); scheme {
	case "", "http", "https", "mailto", "tel":
	default:
		return gitURL{}, webshell.PlainText("The scheme `" + scheme + "` isn't valid. It should be either `http`, `https`, `mailto`, `tel`.")
	}
	return gitURL{u}, nil
}

func (u gitURL) segment(n int) string {
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")
	if n > len(segments) {
		return ""
	}
	return segments[n-1]
}

func validRepository(text string) error {
	in := apiwrite.Input{Map: apiwrite.M("repository_url", text)}
	if text == "" {
		in.Set("repository_url", nil)
	}
	if errs := in.Validate(nil, apiwrite.F("repository_url", "required", "string", apiwrite.GitRepositoryURL(false))); errs.Any() {
		return webshell.PlainText("Invalid repository URL: " + errs.First())
	}
	return nil
}

func publicGithub(u *apiwrite.Unit) (*apiwrite.Record, error) {
	found, err := u.List("github_app", "id", "id=0 AND is_public")
	return append(found, nil)[0], err
}

// parsePublic is ResolveGitRepository::publicGitSource().
func parsePublic(u *apiwrite.Unit, text string) (publicURL, error) {
	out := publicURL{branch: "main"}
	if err := validRepository(text); err != nil {
		return out, err
	}
	parsed, err := parseGitURL(text)
	if err != nil {
		return out, err
	}
	out.host, out.repository = parsed.Host, parsed.segment(1)+"/"+parsed.segment(2)
	if parsed.segment(3) == "tree" {
		path := strings.Trim(parsed.Path, "/")
		out.branch = path
		if _, branch, found := strings.Cut(path, "tree/"); found {
			out.branch = branch
		}
	}
	if !out.isGithub() {
		out.repository = text
		return out, nil
	}
	out.github, err = publicGithub(u)
	return out, err
}

// publicCheck is the state of the form of a public repository.
type publicCheck struct {
	c                          *webauth.Context
	url, branch, base          string
	remaining, reset, selected any
	found                      bool
	at                         publicURL
}

func (s *publicCheck) props() inertia.Props {
	source, repository := "other", any(nil)
	if s.at.github != nil {
		source = "github"
	}
	if s.at.repository != "" {
		repository = s.at.repository
	}
	return inertia.P("repository_url", s.url, "rate_limit_remaining", s.remaining, "rate_limit_reset", s.reset, "git_branch", s.branch, "base_directory", s.base,
		"branchFound", s.found, "selectedBranch", s.selected, "git_repository", repository, "git_source", source)
}

// normalize gives the address in the form that the repository is saved with.
func (s *publicCheck) normalize() error {
	if err := validRepository(s.url); err != nil {
		return err
	}
	if secure := gitsource.HTTPSURL(s.url); secure != "" {
		s.url = secure
	}
	has := func(text string) bool { return strings.Contains(s.url, text) }
	if (strings.HasPrefix(s.url, "https://") || strings.HasPrefix(s.url, "http://")) && !strings.HasSuffix(s.url, ".git") &&
		(!has("github.com") || !has("git.sr.ht")) && !has("tangled") {
		s.url += ".git"
	}
	if has("github.com") {
		s.url = strings.TrimSuffix(s.url, ".git")
	}
	return nil
}

// find looks for the branch at GitHub. The path after /tree/ can also have the base directory.
func (s *publicCheck) find() error {
	if !s.at.isGithub() {
		s.found = true
		return nil
	}
	if s.at.github == nil {
		return webshell.PlainText("The public GitHub source is missing.")
	}
	client := gitClient(s.c)
	source, err := client.Github(s.c, s.at.github.ID())
	if err != nil {
		return err
	}
	original := s.branch
	for branch, lookup := original, 1; ; lookup++ {
		encoded := strings.ReplaceAll(url.QueryEscape(branch), "~", "%7E")
		_, response, err := client.GithubAPI(s.c, source, "/repos/"+s.at.repository+"/branches/"+encoded, "get", nil, true, 0)
		if err == nil {
			s.remaining = response.Header.Get("X-RateLimit-Remaining")
			s.reset = time.Unix(apiwrite.Int(response.Header.Get("X-RateLimit-Reset")), 0).UTC().Format("2006-Jan-02 15:04:05")
			s.branch, s.base, s.found = branch, "/", true
			rest := original
			if _, after, found := strings.Cut(original, branch); found {
				rest = after
			}
			if rest = strings.Trim(rest, "/"); phpvalue.Filled(rest) {
				s.base = "/" + rest
			}
			return nil
		}
		var refused *gitsource.Error
		if errors.As(err, &refused) && refused.Code == http.StatusNotFound && lookup < maxBranchLookups && strings.Contains(branch, "/") {
			branch = branch[:strings.LastIndexByte(branch, '/')]
			continue
		}
		return webshell.PlainText(err.Error())
	}
}

// load is ResolveGitRepository::loadPublicBranch().
func (s *publicCheck) load() error {
	if err := s.normalize(); err != nil {
		return err
	}
	s.branch, s.base = "main", "/"
	err := s.c.Write(func(u *apiwrite.Unit) (err error) {
		s.at, err = parsePublic(u, s.url)
		return err
	})
	if err == nil {
		s.branch = s.at.branch
		err = s.find()
	}
	switch {
	case err == nil:
		if strings.Contains(s.url, "tangled") {
			s.branch = "master"
		}
	case apiwrite.LooseEqual(s.remaining, int64(0)):
		// The form also goes on when GitHub does not answer a client without requests left.
		s.found = true
	case !s.found && s.branch == "main":
		s.branch = "master"
		if err := s.find(); err != nil {
			return err
		}
	default:
		return err
	}
	if s.found {
		s.selected = s.branch
	}
	return nil
}

func checkPublic(c *webauth.Context) (*webauth.Response, error) {
	if _, err := creating(c); err != nil {
		return nil, err
	}
	in := c.Form()
	errs := in.Validate(nil, apiwrite.F("repository_url", "present|nullable|string|max:2048"), apiwrite.F("rate_limit_remaining", "nullable|integer"),
		apiwrite.F("rate_limit_reset", "nullable"), apiwrite.F("git_branch", "nullable|string|max:2048"), apiwrite.F("base_directory", "nullable|string|max:2048"),
		apiwrite.F("selectedBranch", "nullable|string|max:2048"))
	if errs.Any() {
		return nil, webauth.Errors(errs)
	}
	text := func(name, standard string) string {
		if in.Get(name) == nil {
			return standard
		}
		return in.Text(name)
	}
	state := &publicCheck{c: c, url: in.Text("repository_url"), branch: text("git_branch", "main"), base: text("base_directory", "/"),
		remaining: apiwrite.Int(in.Get("rate_limit_remaining")), reset: int64(0), selected: text("selectedBranch", "main")}
	switch reset := in.Get("rate_limit_reset").(type) {
	case nil, []any, *apiwrite.Map:
	default:
		state.reset = reset
	}
	if err := state.load(); err != nil {
		return failedToast(c, err, inertia.P("state", state.props()))
	}
	return c.JSON(http.StatusOK, inertia.P("state", state.props()))
}

// failedToast is errorToast(): the error as a toast, after more props.
func failedToast(c *webauth.Context, err error, more inertia.Props) (*webauth.Response, error) {
	if isMissing(err) {
		return nil, webauth.NotFound
	}
	text, err := webshell.ErrorText(c, err)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusUnprocessableEntity, more.With("toast", webshell.Toast("error", text)))
}

// sourceKinds are the models of the Git Apps.
var sourceKinds = map[string]string{"github": "github_app", "gitlab": "gitlab_app", "gitea": "gitea_app"}

const ownSources = "(team_id=$1 OR is_system_wide) AND NOT is_public"

func appSources(c *webauth.Context, u *apiwrite.Unit, provider, where string, args ...any) ([]*apiwrite.Record, error) {
	usable := " AND access_token IS NOT NULL"
	if provider == "github" {
		usable = " AND app_id IS NOT NULL"
	}
	return u.List(sourceKinds[provider], "id", ownSources+usable+where, append([]any{c.Team.ID}, args...)...)
}

// findSource is gitApp(): an App that the current team can use, for a user who can use the credentials of the team.
func findSource(c *webauth.Context, u *apiwrite.Unit, provider string, id int64) (*apiwrite.Record, error) {
	if err := application.UseTeamCredentials(callIn(c, u)); err != nil {
		return nil, err
	}
	found, err := appSources(c, u, provider, " AND id=$2", id)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		if provider == "github" {
			return nil, missingID("GithubApp", id)
		}
		return nil, webauth.Missing(map[string]string{"gitlab": "GitlabApp", "gitea": "GiteaApp"}[provider])
	}
	return found[0], nil
}

// missingID is the 404 of findOrFail().
func missingID(model string, id int64) *webauth.Abort {
	return &webauth.Abort{Status: http.StatusNotFound, Message: strings.TrimSuffix(webauth.Missing(model).Message, ".") + " " + strconv.FormatInt(id, 10)}
}

// browsed is the Git App of a request that reads its repositories.
type browsed struct {
	client *gitsource.Client
	github *gitsource.Github
	oauth  *gitsource.OAuth
	groups string
}

func browse(c *webauth.Context, in apiwrite.Input) (*browsed, error) {
	if _, err := findPlace(c, false); err != nil {
		return nil, err
	}
	b := &browsed{client: gitClient(c)}
	provider := in.Text("provider")
	var source *apiwrite.Record
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		source, err = findSource(c, u, provider, apiwrite.Int(in.Get("app_id")))
		return err
	})
	if err != nil {
		return nil, err
	}
	switch provider {
	case "github":
		b.github, err = b.client.Github(c, source.ID())
	case "gitlab":
		b.groups = source.Text("group_name")
		b.oauth, err = b.client.Gitlab(c, source.ID())
	default:
		b.oauth, err = b.client.Gitea(c, source.ID())
	}
	return b, err
}

var providerRules = []apiwrite.FieldRules{apiwrite.F("provider", "required|string|in:github,gitlab,gitea"), apiwrite.F("app_id", "required|integer")}

func member(value any, path ...string) any {
	for _, key := range path {
		object, _ := value.(*apiwrite.Map)
		if object == nil {
			return nil
		}
		value = object.Get(key)
	}
	return value
}

func listRepositories(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, providerRules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	b, err := browse(c, in)
	if err != nil {
		return nil, err
	}
	var list []any
	if b.github != nil {
		list, err = b.client.GithubRepositories(c, b.github)
	} else {
		list, err = b.client.OAuthRepositories(c, b.oauth, b.groups)
	}
	if err != nil {
		return failedToast(c, webshell.PlainText(err.Error()), nil)
	}
	out := []inertia.Props{}
	for _, item := range list {
		repository := inertia.P("id", member(item, "id"), "name", member(item, "name"), "full_name", member(item, "full_name"),
			"path_with_namespace", member(item, "path_with_namespace"), "owner", member(item, "owner", "login"), "default_branch", member(item, "default_branch"))
		if b.oauth != nil {
			// The lists of GitLab and Gitea have only the fields that their form shows.
			hidden := map[string]string{"gitlab": "full_name", "gitea": "path_with_namespace"}[b.oauth.Kind]
			repository = repository.With(hidden, nil).With("owner", nil)
			if object, _ := item.(*apiwrite.Map); object != nil && !object.Has("default_branch") {
				repository = repository.With("default_branch", "main")
			}
		}
		out = append(out, repository)
	}
	return c.JSON(http.StatusOK, inertia.P("repositories", out))
}

func listBranches(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	rules := append(providerRules[:2:2], apiwrite.F("repository_id", "nullable|integer"), apiwrite.F("owner", "nullable", "string", "max:255", `regex:/^[a-zA-Z0-9\-_]+$/`),
		apiwrite.F("repository", "nullable", "string", "max:255", `regex:/^[a-zA-Z0-9\-_\.]+$/`), apiwrite.F("path", "nullable|string|max:1024"),
		apiwrite.F("default_branch", "nullable|string|max:255"), apiwrite.F("base_directory", "nullable|string|max:2048"))
	if errs := in.Validate(nil, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	b, err := browse(c, in)
	if err != nil {
		return nil, err
	}
	var list []any
	switch {
	case b.github != nil && (apiwrite.Blank(in.Get("owner")) || apiwrite.Blank(in.Get("repository"))):
		const text = "Select a repository first."
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", inertia.P("selected_repository_id", []string{text}), "toast", webshell.Toast("error", text)))
	case b.github != nil:
		list, err = b.client.GithubBranches(c, b.github, in.Text("owner"), in.Text("repository"))
	case b.oauth.Kind == "gitlab":
		list, err = b.client.OAuthBranches(c, b.oauth, strconv.FormatInt(apiwrite.Int(in.Get("repository_id")), 10))
	default:
		list, err = b.client.OAuthBranches(c, b.oauth, in.Text("path"))
	}
	if err != nil {
		return failedToast(c, webshell.PlainText(err.Error()), nil)
	}
	standard := "main"
	if in.Get("default_branch") != nil {
		standard = in.Text("default_branch")
	}
	names, selected := []string{}, any("main")
	if len(list) > 0 {
		if first, ok := list[0].(*apiwrite.Map); ok && first.Has("name") {
			selected = first.Get("name")
		}
	}
	for _, branch := range list {
		if name, ok := member(branch, "name").(string); ok {
			if names = append(names, name); name == standard {
				selected = standard
			}
		}
	}
	return c.JSON(http.StatusOK, inertia.P("branches", names, "selected", selected))
}

// gitAppProps are the Apps of a provider, and the form that connects a new one.
func gitAppProps(c *webauth.Context, u *apiwrite.Unit, name string) (inertia.Props, error) {
	provider := map[string]string{"gh": "github"}[name]
	if provider == "" {
		provider = name
	}
	sources, err := appSources(c, u, provider, "")
	if err != nil {
		return nil, err
	}
	apps := []inertia.Props{}
	for _, source := range sources {
		app := inertia.P("id", source.ID(), "name", source.Get("name"), "htmlUrl", source.Get("html_url"))
		if provider == "github" {
			account := source.Get("installation_account")
			if !apiwrite.Bool(account) {
				if account = source.Get("organization"); apiwrite.Blank(account) {
					account = nil
				} else {
					account = strings.Trim(apiwrite.String(account), "/ \t\n\r\x00\x0b")
				}
			}
			install, err := installationURL(c, u, source)
			if err != nil {
				return nil, err
			}
			app = app.With("accountName", account).With("installationUrl", install)
		}
		apps = append(apps, app)
	}
	form, err := sourceForm(c, provider)
	return inertia.P("apps", apps, "sourcesUrl", c.Path("source.all"), "createSource", inertia.P("teamId", c.Team.ID, "form", form)), err
}

// installationURL is getInstallationPath(). GitHub sends the state back, and PHP and Go accept it once.
func installationURL(c *webauth.Context, u *apiwrite.Unit, app *apiwrite.Record) (string, error) {
	cache, err := u.Cache()
	if err != nil {
		return "", err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return "", errors.New("the page needs the Redis cache")
	}
	state := websession.Random(64)
	err = redis.PutValue(c, fmt.Sprintf("github-app-setup-state:%x", sha256.Sum256([]byte(state))),
		apiwrite.M("action", "install", "github_app_id", app.ID(), "team_id", app.Get("team_id"), "user_id", c.User.ID), time.Hour)
	return gitsource.InstallURL(app, application.Kebab(app.Text("name")), state), err
}

// sourceForm is SourceController::createForms() for one provider.
func sourceForm(c *webauth.Context, provider string) (inertia.Props, error) {
	name, err := apiwrite.RandomName()
	if err != nil {
		return nil, err
	}
	html := map[string]string{"github": "https://github.com", "gitlab": "https://gitlab.com", "gitea": "https://gitea.com"}[provider]
	api := map[string]string{"github": "https://api.github.com", "gitlab": "https://gitlab.com/api/v4", "gitea": "https://gitea.com/api/v1"}[provider]
	values := inertia.P("name", name[:min(30, len(name))])
	if provider == "gitlab" {
		values = values.With("group_name", "")
	} else {
		values = values.With("organization", "")
	}
	values = values.With("html_url", html).With("api_url", api)
	if provider == "github" {
		values = values.With("use_for_pull_request_previews", true).With("use_for_github_runners", false)
	}
	values = values.With("custom_user", "git").With("custom_port", 22).With("is_system_wide", false)
	form := inertia.P("url", c.Path("source.create", "provider", provider), "canCreate", c.Team.Admin(), "showsSystemWide", !c.Cloud() && (provider == "gitea" || c.User.InstanceAdmin()), "values", values)
	if provider == "gitea" {
		hosted := inertia.Props{}
		for _, host := range []string{"gitea.com", "codeberg.org"} {
			hosted = hosted.With(host, inertia.P("html_url", "https://"+host, "api_url", "https://"+host+"/api/v1"))
		}
		form = form.With("hostedProviders", hosted)
	}
	return form, nil
}

// deployKeyOptions are the keys that the user can use for a repository.
func deployKeyOptions(c *webauth.Context, u *apiwrite.Unit) ([]inertia.Props, error) {
	out, call := []inertia.Props{}, callIn(c, u)
	if err := application.UseTeamCredentials(call); apiwrite.IsDenied(err) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	where := "team_id=$1"
	if c.App.Env != "local" {
		where += " AND id<>0"
	}
	keys, err := u.List("private_key", "id", where, c.Team.ID)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		if err := application.UseDeployKey(call, key.ID()); apiwrite.IsDenied(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, inertia.P("id", key.ID(), "name", key.Get("name"), "description", key.Get("description")))
	}
	return out, nil
}

func uploadsToS3(u *apiwrite.Unit) (bool, error) {
	id, err := sitearchive.New(u).Configured()
	return id != 0, err
}
