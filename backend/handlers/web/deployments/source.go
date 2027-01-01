package deployments

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/config"
	"app/internal/createapplication"
	"app/internal/deployqueue"
	"app/internal/dockerconf"
	"app/internal/gitclone"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/models"

	"go.laravel.com/str"
)

// Source is the section with the Git repository of an application.
var Source = resources.Section{Component: "Source", Props: sourceProps}

const teamCredentials = "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages."

var urlCredentials = regexp.MustCompile(`(?i)^(https?://)[^/@\s]*@`)

func locate(p *resources.Page) (gitclone.Access, error) {
	return (&gitclone.Credentials{DB: p.App.DB}).Locate(p, p.Record)
}

func sourceProps(p *resources.Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	team := p.Place.Access.Allows("write", "", "", "")
	source, err := gitApp(p.Unit, app)
	if err != nil {
		return nil, err
	}
	access, err := locate(p)
	if err != nil {
		return nil, err
	}
	repository := app.GitRepository
	if !update {
		repository = urlCredentials.ReplaceAllString(repository, "$1")
	}
	host := access.SSHHost()
	fingerprints, err := hostKeyFingerprints(p, host)
	if err != nil {
		return nil, err
	}
	var install, key any
	if source != nil && source.Model.Type == "github_app" && source.Raw("is_public") == false {
		if install, err = installURL(p, source); err != nil {
			return nil, err
		}
	}
	if id := app.PrivateKeyID; id != nil {
		used, err := models.Find[models.PrivateKey](p.Unit.Ctx, *id)
		if err != nil {
			return nil, err
		}
		var name any
		if used != nil {
			name = used.Name
		}
		key = inertia.P("id", *id, "name", name)
	}
	keys, sources := []inertia.Props{}, []inertia.Props{}
	current := any(nil)
	if source != nil {
		current = sourceCard(source)
	}
	if update && team {
		if keys, err = deployKeys(p); err != nil {
			return nil, err
		}
		if sources, err = otherSources(p); err != nil {
			return nil, err
		}
	}
	return inertia.P("canUpdate", update,
		"form", inertia.P("gitRepository", repository, "gitBranch", app.GitBranch, "gitCommitSha", app.GitCommitSha,
			"gitSshKnownHosts", phpvalue.Nullable(app.GitSSHKnownHosts), "gitHttpsUsername", phpvalue.Nullable(app.GitHTTPSUsername), "gitHttpsPassword", nil),
		"hasGitHttpsPassword", resourcepage.Filled(p.Record, "git_https_password"),
		"links", inertia.P("repository", phpvalue.OrNil(gitsource.BranchURL(app, source)), "gitApp", install, "commits", phpvalue.OrNil(gitsource.CommitsURL(app, source))),
		"showHostKeys", host != nil || resourcepage.Filled(p.Record, "git_ssh_known_hosts"),
		"fingerprints", fingerprints,
		"showHttpsCredentials", !access.DeployKey && access.Source == nil,
		"privateKey", key, "privateKeys", keys, "currentSource", current, "sources", sources,
		"url", p.Link("source.save")), nil
}

// installURL also saves the one-time state of the link, which the PHP webhook of the installation reads.
func installURL(p *resources.Page, source *apiwrite.Record) (string, error) {
	env, err := resourcepage.Environment(p.Context)
	if err != nil {
		return "", err
	}
	app, err := models.Of[models.GithubApp](source)
	if err != nil {
		return "", err
	}
	state := str.Random(64)
	sum := sha256.Sum256([]byte(state))
	saved := phpserialize.List()
	for _, pair := range [][2]any{{"action", "install"}, {"github_app_id", app.ID}, {"team_id", app.TeamID}, {"user_id", p.User.ID}} {
		saved.Set(pair[0].(string), phpserialize.From(pair[1]))
	}
	err = env.Cache.PutValue(p, "github-app-setup-state:"+hex.EncodeToString(sum[:]), saved, time.Hour)
	return gitsource.InstallURL(app, application.Kebab(app.Name), state), err
}

func lineID(line string) string {
	sum := sha1.Sum([]byte(line))
	return hex.EncodeToString(sum[:])
}

func hostKeyFingerprints(p *resources.Page, host *gitclone.SSHHost) ([]inertia.Props, error) {
	out := []inertia.Props{}
	if host != nil && slices.Contains(gitclone.PinnedHosts(), strings.ToLower(host.Host)) {
		env, err := resourcepage.Environment(p.Context)
		if err != nil {
			return nil, err
		}
		lines, err := gitclone.ProviderHostKeys(p, env.Cache)
		if err != nil {
			return nil, err
		}
		name := strings.ToLower(host.Host)
		for _, line := range lines {
			if gitclone.NamesHost(line, name) {
				_, kind, fingerprint := gitclone.Fingerprint(line)
				out = append(out, inertia.P("id", "published-"+lineID(line), "published", true, "host", name, "type", kind, "fingerprint", fingerprint))
			}
		}
	}
	for _, line := range gitclone.SavedHostKeys(p.Record.Text("git_ssh_known_hosts")) {
		out = append(out, append(inertia.P("id", lineID(line), "published", false), fingerprintProps(line)...))
	}
	return out, nil
}

func fingerprintProps(line string) inertia.Props {
	host, kind, fingerprint := gitclone.Fingerprint(line)
	return inertia.P("host", host, "type", kind, "fingerprint", fingerprint)
}

// mayDeployWith is the policy useAsDeployKey: only an admin uses the key of the Coolify host.
func mayDeployWith(p *resources.Page, key *models.PrivateKey) error {
	ofHost, err := models.Exists[models.Server](p.Unit.Ctx, "private_key_id=$1 AND (id=0 OR ip='host.docker.internal')", key.ID)
	if err != nil || !ofHost && key.ID != 0 {
		return err
	}
	return resourcepage.CallOf(p).AuthorizeAdmin("Only an admin can use the private key of the server that runs Coolify as a deploy key.")
}

func deployKeys(p *resources.Page) ([]inertia.Props, error) {
	list, err := models.ListOwned[models.PrivateKey](p.Unit.Ctx, p.TeamID, "id", "true")
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, key := range list {
		if used := p.Record.Raw("private_key_id"); used != nil && apiwrite.Int(used) == key.ID {
			continue
		}
		err := mayDeployWith(p, key)
		if _, denied := apiwrite.Failure(err); denied {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, inertia.P("id", key.ID, "name", key.Name))
	}
	return out, nil
}

// otherSources is ChangeApplicationSource::otherSources().
func otherSources(p *resources.Page) ([]inertia.Props, error) {
	var found []*apiwrite.Record
	for _, kind := range []string{"github_app", "gitlab_app", "gitea_app"} {
		list, err := p.Unit.List(kind, "id", "(team_id=$1 OR is_system_wide) AND NOT is_public", p.TeamID)
		if err != nil {
			return nil, err
		}
		for _, source := range list {
			switch {
			case source.Model.Class == p.Record.Text("source_type") && apiwrite.Int(p.Record.Raw("source_id")) == source.ID() && p.Record.Raw("source_id") != nil:
			case kind == "github_app" && source.Raw("app_id") == nil:
			case kind != "github_app" && (source.Text("access_token") == "" || source.Text("refresh_token") == ""):
			default:
				found = append(found, source)
			}
		}
	}
	slices.SortStableFunc(found, func(a, b *apiwrite.Record) int { return strings.Compare(a.Text("name"), b.Text("name")) })
	out := []inertia.Props{}
	for _, source := range found {
		out = append(out, sourceCard(source))
	}
	return out, nil
}

func sourceCard(source *apiwrite.Record) inertia.Props {
	subtitle, account := "", ""
	switch source.Model.Type {
	case "github_app":
		if account = source.Text("installation_account"); account == "" || account == "0" {
			account = strings.Trim(source.Text("organization"), "/ \t\n\r\x00\x0b")
		}
		subtitle = "GitHub"
		if apiwrite.Blank(account) && apiwrite.Bool(source.Raw("is_public")) {
			return inertia.P("id", source.ID(), "type", source.Model.Class, "name", source.Text("name"), "subtitle", "Public GitHub")
		}
	case "gitlab_app":
		subtitle, account = "GitLab", source.Text("group_name")
	case "gitea_app":
		subtitle, account = "Gitea", source.Text("organization")
	default:
		return inertia.P("id", source.ID(), "type", source.Model.Class, "name", source.Text("name"), "subtitle", "Git source")
	}
	if apiwrite.Blank(account) {
		account = "Personal account"
	}
	return inertia.P("id", source.ID(), "type", source.Model.Class, "name", source.Text("name"), "subtitle", subtitle+" · "+account)
}

// underField is a validation error that the page shows under its field. The others become a toast.
type underField struct{ *webauth.Invalid }

func (e underField) Unwrap() error { return e.Invalid }

func sourceErrors(errs *apiwrite.Errors) error {
	if errs.Has("gitSshKnownHosts") {
		return underField{webauth.Errors(errs)}
	}
	return errors.New(errs.Summary())
}

func SaveSource(p *resources.Page) (*webauth.Response, error) {
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	if !gitsource.GitBased(app) {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	in, err := resourcepage.Validate(p.Context, apiwrite.F("action", "required|string|in:submit,setPrivateKey,removeHostKey,fetchHostKeys,acceptFetchedHostKeys,removeGitHttpsCredential,changeSource"))
	if err != nil {
		return nil, err
	}
	if err := p.Authorize("update"); err != nil {
		return nil, err
	}
	run := map[string]func(*resources.Page, apiwrite.Input) (*webauth.Response, error){
		"submit": submitSource, "setPrivateKey": setPrivateKey, "removeHostKey": removeHostKey, "fetchHostKeys": fetchHostKeys,
		"acceptFetchedHostKeys": acceptHostKeys, "removeGitHttpsCredential": removeHTTPSCredential, "changeSource": changeSource,
	}[in.Text("action")]
	response, err := run(p, in)
	if err == nil {
		return response, nil
	}
	if field, ok := err.(underField); ok {
		return nil, field.Invalid
	}
	switch err.(type) {
	case *webauth.Abort:
		return nil, err
	}
	if reply, ok := apiwrite.Failure(err); ok && (reply.Status == http.StatusForbidden || reply.Status == http.StatusNotFound) {
		return nil, err
	}
	return resources.Error(p.Context, phpvalue.EscapeHTML(err.Error()))
}

var sourceFields = []string{"gitRepository", "gitBranch", "gitCommitSha", "gitSshKnownHosts", "gitHttpsUsername", "gitHttpsPassword"}

func sourceForm(in apiwrite.Input) (apiwrite.Input, error) {
	values := apiwrite.Input{Map: apiwrite.M()}
	for _, field := range sourceFields {
		switch value := in.Get(field).(type) {
		case []any, *apiwrite.Map:
			return values, underField{webauth.Fail(field, "The field must be a string.")}
		case nil:
			values.Set(field, nil)
		default:
			values.Set(field, apiwrite.String(value))
		}
	}
	return values, nil
}

// loadedKeys is the text of the host keys when the page was opened.
func loadedKeys(in apiwrite.Input) string {
	text, _ := in.Get("loadedGitSshKnownHosts").(string)
	return text
}

func submitSource(p *resources.Page, in apiwrite.Input) (*webauth.Response, error) {
	values, err := sourceForm(in)
	if err != nil {
		return nil, err
	}
	if values.Text("gitCommitSha") == "" {
		values.Set("gitCommitSha", "HEAD")
	}
	loaded := loadedKeys(in)
	lines := slices.DeleteFunc(gitclone.HostKeyLines(values.Text("gitSshKnownHosts")), func(line string) bool { return line == "" })
	known := func(message string) error { return underField{webauth.Fail("gitSshKnownHosts", message)} }
	if slices.ContainsFunc(lines, func(line string) bool { return !gitclone.ValidHostKey(line) }) {
		return nil, known(`Each line must be "host key-type key" (for example "[git.example.com]:2222 ssh-ed25519 AAAA..."). Hashed hosts and comments are not supported.`)
	}
	if !apiwrite.Blank(values.Get("gitHttpsUsername")) && apiwrite.Blank(values.Get("gitHttpsPassword")) && !resourcepage.Filled(p.Record, "git_https_password") {
		return nil, errors.New("Enter the password or token for this username.")
	}
	before := gitclone.HostKeyLines(loaded)
	if slices.ContainsFunc(lines, func(line string) bool { return gitclone.NamesPublishedHost(line) && !slices.Contains(before, line) }) {
		return nil, known("Coolify always uses the published host keys of " + strings.Join(gitclone.PublishedHosts(), ", ") + ". Remove the lines of these hosts.")
	}
	if err := persistSource(p, values, loaded); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Application source updated!")
}

// persistSource is SaveApplicationSource with its validation.
func persistSource(p *resources.Page, values apiwrite.Input, loaded string) error {
	app, hadPassword := p.Record, resourcepage.Filled(p.Record, "git_https_password")
	if errs := values.Validate(nil, apiwrite.F("gitRepository", "required|string"), apiwrite.F("gitBranch", "required|string", apiwrite.GitBranch),
		apiwrite.F("gitCommitSha", "nullable|string", `regex:/^[a-zA-Z0-9][a-zA-Z0-9._\-\/]*$/`), apiwrite.F("gitSshKnownHosts", "nullable|string|max:65535"),
		apiwrite.F("gitHttpsUsername", "nullable|string|max:255", `regex:/^[^:\r\n]*$/`), apiwrite.F("gitHttpsPassword", "nullable|string|max:2048", `regex:/^[^\r\n]*$/`)); errs.Any() {
		return sourceErrors(errs)
	}
	attributes := apiwrite.M("git_repository", values.Get("gitRepository"), "git_branch", values.Get("gitBranch"), "git_commit_sha", values.Get("gitCommitSha"))
	changed := values.Text("gitRepository") != apiwrite.String(app.OriginalRaw("git_repository"))
	if changed {
		if errs := values.Validate(nil, apiwrite.F("gitRepository", "required|string", apiwrite.GitRepositoryURL(true))); errs.Any() {
			return errors.New(errs.Summary())
		}
		found, err := resolveRepository(p, values.Text("gitRepository"))
		if err != nil {
			return err
		}
		if found != nil {
			attributes.Set("git_repository", found.Path)
			attributes.Set("repository_project_id", found.ID)
		}
	}
	if changed || slices.Contains(app.Dirty(), "private_key_id") {
		if withKey, err := clonesWithKey(p); err != nil {
			return err
		} else if withKey {
			address, err := createapplication.KeyAddress(values.Text("gitRepository"))
			if err != nil {
				return err
			}
			attributes.Set("git_repository", address)
		}
	}
	if keys := gitclone.SavedHostKeys(values.Text("gitSshKnownHosts")); !slices.Equal(keys, gitclone.SavedHostKeys(loaded)) {
		attributes.Set("git_ssh_known_hosts", phpvalue.OrNil(strings.Join(keys, "\n")))
	}
	if !apiwrite.Blank(values.Get("gitHttpsPassword")) {
		attributes.Set("git_https_username", values.Get("gitHttpsUsername"))
		attributes.Set("git_https_password", values.Get("gitHttpsPassword"))
	} else if hadPassword {
		attributes.Set("git_https_username", values.Get("gitHttpsUsername"))
	}
	if err := app.Fill(attributes); err != nil {
		return err
	}
	return p.Unit.Save(app)
}

// resolveRepository asks the private Git source that the application clones from, or gives nil without one.
func resolveRepository(p *resources.Page, repository string) (*gitsource.Resolved, error) {
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	source, err := gitApp(p.Unit, app)
	if err != nil || source == nil || apiwrite.Bool(source.Raw("is_public")) || app.PrivateKeyID != nil && *app.PrivateKeyID > 0 {
		return nil, err
	}
	found, err := gitsource.ResolveAt(resourcepage.CallOf(p), source, repository)
	return &found, err
}

// clonesWithKey tells if the application clones with its deploy key. The key of localhost (ID 0) counts only without a source.
func clonesWithKey(p *resources.Page) (bool, error) {
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return false, err
	}
	if app.PrivateKeyID == nil || *app.PrivateKeyID > 0 {
		return app.PrivateKeyID != nil, nil
	}
	source, err := gitApp(p.Unit, app)
	return source == nil, err
}

func setPrivateKey(p *resources.Page, in apiwrite.Input) (*webauth.Response, error) {
	if err := resourcepage.CallOf(p).AuthorizeTeam("write", teamCredentials); err != nil {
		return nil, err
	}
	if errs := in.Validate(nil, apiwrite.F("privateKeyId", "required|integer")); errs.Any() {
		return nil, errors.New(errs.Summary())
	}
	id := apiwrite.Int(in.Get("privateKeyId"))
	key, err := models.FirstOwned[models.PrivateKey](p.Unit.Ctx, p.TeamID, "id", "id=$2", id)
	if err != nil {
		return nil, err
	}
	if key == nil {
		return nil, resourcepage.MissingID("PrivateKey", id)
	}
	if err := mayDeployWith(p, key); err != nil {
		return nil, err
	}
	if err := p.Record.Set("private_key_id", key.ID); err != nil {
		return nil, err
	}
	values, err := sourceForm(in)
	if err != nil {
		return nil, err
	}
	if err := persistSource(p, values, loadedKeys(in)); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Private key updated!")
}

func saveHostKeys(p *resources.Page, lines []string) error {
	if err := p.Record.Set("git_ssh_known_hosts", phpvalue.OrNil(strings.Join(lines, "\n"))); err != nil {
		return err
	}
	return p.Unit.Save(p.Record)
}

func removeHostKey(p *resources.Page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil, apiwrite.F("id", "required|string|max:64")); errs.Any() {
		return nil, errors.New(errs.Summary())
	}
	lines := slices.DeleteFunc(gitclone.SavedHostKeys(p.Record.Text("git_ssh_known_hosts")), func(line string) bool { return lineID(line) == in.Text("id") })
	if err := saveHostKeys(p, lines); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Host key removed.")
}

func acceptHostKeys(p *resources.Page, in apiwrite.Input) (*webauth.Response, error) {
	valid := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		if text, ok := value.(string); !ok || !gitclone.ValidHostKey(text) {
			return []string{"The host key is not valid."}
		}
		return nil
	})
	if errs := in.Validate(nil, apiwrite.F("fetched", "required|array|max:50"), apiwrite.F("fetched.*", "required|string|max:16384", valid)); errs.Any() {
		return nil, errors.New(errs.Summary())
	}
	var fetched []string
	switch list := in.Get("fetched").(type) {
	case []any:
		for _, line := range list {
			fetched = append(fetched, apiwrite.String(line))
		}
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			fetched = append(fetched, apiwrite.String(list.Get(key)))
		}
	}
	if err := saveHostKeys(p, gitclone.ReplaceHostKeys(p.Record.Text("git_ssh_known_hosts"), fetched)); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Host keys saved. Later deployments accept only these keys.")
}

func removeHTTPSCredential(p *resources.Page, _ apiwrite.Input) (*webauth.Response, error) {
	for _, field := range []string{"git_https_username", "git_https_password"} {
		if err := p.Record.Set(field, nil); err != nil {
			return nil, err
		}
	}
	if err := p.Unit.Save(p.Record); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "HTTPS credentials removed.")
}

func changeSource(p *resources.Page, in apiwrite.Input) (*webauth.Response, error) {
	if err := resourcepage.CallOf(p).AuthorizeTeam("write", teamCredentials); err != nil {
		return nil, err
	}
	if errs := in.Validate(nil, apiwrite.F("sourceId", "required|integer"), apiwrite.F("sourceType", "required|string")); errs.Any() {
		return nil, errors.New(errs.Summary())
	}
	id, kind := apiwrite.Int(in.Get("sourceId")), ""
	for _, known := range []string{"github_app", "gitlab_app", "gitea_app"} {
		if apiwrite.ModelOf(known).Class == in.Text("sourceType") {
			kind = known
		}
	}
	if kind == "" {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	source, err := webplace.First(p.Unit, kind, "id", "id=$1 AND (team_id=$2 OR is_system_wide)", id, p.TeamID)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, resourcepage.MissingID(strings.TrimPrefix(in.Text("sourceType"), `App\Models\`), id)
	}
	if err := p.Record.Fill(apiwrite.M("source_id", source.ID(), "source_type", source.Model.Class, "repository_project_id", nil)); err != nil {
		return nil, err
	}
	if err := p.Unit.Save(p.Record); err != nil {
		return nil, err
	}
	found, err := gitsource.ResolveAt(resourcepage.CallOf(p), source, p.Record.Text("git_repository"))
	if err != nil {
		return nil, err
	}
	if err := p.Record.Set("repository_project_id", found.ID); err != nil {
		return nil, err
	}
	if err := p.Unit.Save(p.Record); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Source updated!")
}

func fetchHostKeys(p *resources.Page, _ apiwrite.Input) (*webauth.Response, error) {
	access, err := locate(p)
	if err != nil {
		return nil, err
	}
	var toasts []resources.Toast
	reply := func(fetched []string) (*webauth.Response, error) {
		fingerprints := []inertia.Props{}
		for _, line := range fetched {
			fingerprints = append(fingerprints, fingerprintProps(line))
		}
		if fetched == nil {
			fetched = []string{}
		}
		return resourcepage.Answer(p.Context, inertia.P("fetched", fetched, "fingerprints", fingerprints), toasts...)
	}
	host := access.SSHHost()
	hosts := gitclone.HostsToScan(host, p.Record.Text("git_ssh_known_hosts"))
	if host == nil && len(hosts) == 0 {
		toasts = append(toasts, resourcepage.Failure("The repository does not use SSH."))
		return reply(nil)
	}
	env, err := resourcepage.Environment(p.Context)
	if err != nil {
		return nil, err
	}
	cache := env.Cache
	if host != nil {
		if provider := gitclone.Publisher(host.Host); provider != "" {
			if err := p.Unit.Commit(); err != nil {
				return nil, err
			}
			count, err := gitclone.FetchPublished(p, p.Unit.HTTP, cache, provider)
			if err != nil {
				return nil, err
			}
			toasts = append(toasts, resourcepage.Success(phpvalue.EscapeHTML(fmt.Sprintf("Deployments now use the %d host keys that %s publishes.", count, host.Host))))
		}
	}
	if len(hosts) == 0 {
		return reply(nil)
	}
	sent, err := scanHostKeys(p, hosts)
	if err != nil {
		return nil, err
	}
	provider, err := gitclone.ProviderHostKeys(p, cache)
	if err != nil {
		return nil, err
	}
	builtIn := gitclone.BuiltInKeys(provider)
	fetched := slices.DeleteFunc(slices.Clone(sent), func(line string) bool { return slices.Contains(builtIn, line) })
	switch {
	case len(sent) == 0:
		names := make([]string, len(hosts))
		for i, host := range hosts {
			names[i] = fmt.Sprintf("%s (port %d)", host.Host, host.Port)
		}
		toasts = append(toasts, resourcepage.Failure(phpvalue.EscapeHTML("Could not read the host keys of "+strings.Join(names, ", ")+". To add a key, click Edit manually and paste it.")))
	case len(fetched) == 0:
		toasts = append(toasts, resourcepage.Success("The host sends the built-in published keys. Nothing to accept."))
	}
	return reply(fetched)
}

// scanHostKeys is Application::fetchGitSshHostKeys(). The first server that reads keys is used.
func scanHostKeys(p *resources.Page, hosts []gitclone.SSHHost) ([]string, error) {
	image, err := dockerconf.HelperImage(p, p.Unit.Tx, config.Get().Paths.Root)
	if err != nil {
		return nil, err
	}
	network, server, err := resourcepage.PrimaryNetwork(p)
	if err != nil {
		return nil, err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	targets, err := deployqueue.BuildServers(p.Unit, app, server.ID)
	if err != nil {
		return nil, err
	}
	if err := p.Unit.Commit(); err != nil {
		return nil, err
	}
	for i, id := range append(targets, server.ID) {
		on := ""
		if i == len(targets) {
			on = network.Text("network")
		}
		target, err := remote.LoadServer(p, p.App.DB, id)
		if err != nil {
			return nil, err
		}
		out, err := p.Unit.Remote.Run(p, target, gitclone.ScanCommands(hosts, image, on), remote.Opts{IgnoreErrors: true})
		if err != nil {
			return nil, err
		}
		if lines := gitclone.SavedHostKeys(out.Text); len(lines) > 0 {
			return lines, nil
		}
	}
	return nil, nil
}
