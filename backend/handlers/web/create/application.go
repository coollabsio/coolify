package create

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	composephp "app/internal/compose/php"
	"app/internal/createapplication"
	"app/internal/envvars"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/newresource"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/services"
	"app/internal/sitearchive"
	"app/internal/webauth"
	"app/internal/webshell"
)

// applicationForm is a request that creates an application.
type applicationForm struct {
	c     *webauth.Context
	in    apiwrite.Input
	place *places.Place
	// The address of the page of the new resource.
	location string
}

func StoreApplication(c *webauth.Context) (*webauth.Response, error) {
	f := &applicationForm{c: c, in: c.Form()}
	if errs := f.in.Validate(nil, apiwrite.F("flow", "required|string|in:"+strings.Join(createFlows, ","))); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	switch flow := f.in.Text("flow"); flow {
	case "dockerfile":
		return f.dockerfile()
	case "docker-image":
		return f.image()
	case "private-deploy-key":
		return f.deployKey()
	case "static-archive":
		return f.archive()
	case "docker-compose-empty":
		return f.answer(f.compose())
	case "public":
		return f.answer(f.public())
	case "private-gh-app":
		return f.answer(f.github())
	default:
		return f.answer(f.provider(strings.TrimSuffix(strings.TrimPrefix(flow, "private-"), "-app")))
	}
}

// answer gives the address of the new resource, or the toast of the error.
func (f *applicationForm) answer(err error) (*webauth.Response, error) {
	if err != nil {
		return failedToast(f.c, err, nil)
	}
	return f.c.JSON(http.StatusOK, inertia.P("redirect", f.location))
}

// failed is fieldErrors(): the messages below the fields, with the values that the form shows.
func (f *applicationForm) failed(errs any, values inertia.Props) (*webauth.Response, error) {
	if values == nil {
		values = inertia.Props{}
	}
	return f.c.JSON(http.StatusUnprocessableEntity, inertia.P("values", values, "errors", errs))
}

// target finds the destination and the environment, and checks that the user can create an application in it.
func (f *applicationForm) target(u *apiwrite.Unit) (createapplication.Place, error) {
	at, err := findPlacement(newresource.Call(f.c, u), f.destination())
	if err != nil {
		return createapplication.Place{}, err
	}
	if at == nil {
		return createapplication.Place{}, webshell.PlainText("Destination not found.")
	}
	if f.place, err = creating(f.c); err != nil {
		return createapplication.Place{}, err
	}
	return createapplication.Place{Environment: f.place.Environment.ID, Server: at.Server.ID(), Destination: at.Record}, nil
}

func (f *applicationForm) destination() string { return textOf(f.in, "destination") }

func (f *applicationForm) created(app *apiwrite.Record) {
	f.location = f.c.RouteURL("project.application.configuration", append(f.place.Params(), "application_uuid", app.UUID())...)
}

// needsDestination makes the 500 of the forms that throw without a destination.
func needsDestination(err error) error {
	if err == webshell.PlainText("Destination not found.") {
		return &webauth.Abort{Status: http.StatusInternalServerError, Message: "Destination not found."}
	}
	return err
}

func (f *applicationForm) dockerfile() (*webauth.Response, error) {
	source := textOf(f.in, "dockerfile")
	in := apiwrite.Input{Map: apiwrite.M("dockerfile", source)}
	if errs := in.Validate(nil, apiwrite.F("dockerfile", "required")); errs.Any() {
		return f.failed(errs, nil)
	}
	return f.create(func(c *apiwrite.Call, at createapplication.Place) (*apiwrite.Record, error) {
		return createapplication.CreateDockerfile(c, at, source)
	})
}

func (f *applicationForm) create(make func(*apiwrite.Call, createapplication.Place) (*apiwrite.Record, error)) (*webauth.Response, error) {
	err := f.c.Write(func(u *apiwrite.Unit) error {
		at, err := f.target(u)
		if err != nil {
			return err
		}
		app, err := make(newresource.Call(f.c, u), at)
		if err == nil {
			f.created(app)
		}
		return err
	})
	if err != nil {
		return nil, needsDestination(err)
	}
	return f.answer(nil)
}

func (f *applicationForm) image() (*webauth.Response, error) {
	name, tag, digest := createapplication.SplitReference(textOf(f.in, "imageName"), textOf(f.in, "imageTag"), textOf(f.in, "imageSha256"))
	values := inertia.P("imageName", name, "imageTag", tag, "imageSha256", digest)
	in := apiwrite.Input{Map: apiwrite.M("imageName", name, "imageTag", tag, "imageSha256", digest)}
	errs := in.Validate(nil, apiwrite.F("imageName", append([]any{"required"}, apiwrite.RulesOf("dockerImageNameRules()")[1:]...)...),
		apiwrite.F("imageTag", apiwrite.RulesOf("dockerImageTagRules()")...), apiwrite.F("imageSha256", "nullable", "string", "regex:/^[a-f0-9]{64}$/i"))
	if !errs.Any() && apiwrite.Bool(tag) && apiwrite.Bool(digest) {
		const both = "Provide either a tag or SHA256 digest, not both."
		errs.Add("imageTag", both)
		errs.Add("imageSha256", both)
	}
	if errs.Any() {
		return f.failed(errs, values)
	}
	return f.create(func(c *apiwrite.Call, at createapplication.Place) (*apiwrite.Record, error) {
		return createapplication.CreateImage(c, at, name, tag, digest)
	})
}

func (f *applicationForm) compose() error {
	source := textOf(f.in, "dockerComposeRaw")
	in := apiwrite.Input{Map: apiwrite.M("dockerComposeRaw", source)}
	if errs := in.Validate(nil, apiwrite.F("dockerComposeRaw", "required")); errs.Any() {
		return webauth.Errors(errs)
	}
	if err := checkCompose(source); err != nil {
		return err
	}
	p, err := creating(f.c)
	if err != nil {
		return err
	}
	return f.c.Write(func(u *apiwrite.Unit) error {
		at, err := findPlacement(newresource.Call(f.c, u), f.destination())
		if err != nil {
			return err
		}
		if at == nil {
			return webshell.PlainText("Destination not found.")
		}
		return u.InTransaction(func() (err error) {
			f.location, err = newresource.CreateService(f.c, u, p, services.NewService{Environment: p.Environment.ID, Server: at.Server.ID(), Destination: at.Record, Compose: source})
			return err
		})
	})
}

// checkCompose is CreateComposeService::validateCompose().
func checkCompose(source string) error {
	document, err := compose.ParseDocument(source)
	if err != nil {
		return webshell.PlainText(err.Error())
	}
	services := (*composephp.Array)(nil)
	if root, ok := document.(*composephp.Array); ok {
		services, _ = root.Get("services").(*composephp.Array)
	}
	if services == nil || services.Len() == 0 || services.IsList() {
		return webshell.PlainText(`The Docker Compose file must define at least one service under "services".`)
	}
	if err := compose.Validate(source); err != nil {
		return webshell.PlainText(err.Error())
	}
	return nil
}

func (f *applicationForm) archive() (*webauth.Response, error) {
	p, err := creating(f.c)
	if err != nil {
		return nil, err
	}
	f.place = p
	return f.answer(f.publish())
}

func (f *applicationForm) publish() error {
	c, id := f.c, f.in.Text("uploadId")
	if errs := f.in.Validate(nil, apiwrite.F("uploadId", "required|string|max:255")); errs.Any() {
		return webauth.Errors(errs)
	}
	// Each step is saved: a site whose first deployment fails stays.
	var app *apiwrite.Record
	err := c.Write(func(u *apiwrite.Unit) error {
		call := newresource.Call(c, u)
		at, err := findPlacement(call, f.destination())
		if err != nil {
			return err
		}
		if at == nil {
			return webshell.PlainText("Destination not found.")
		}
		if err := sitearchive.New(u).Verify(c.Team.ID, id); err != nil {
			return err
		}
		app, err = createapplication.CreateArchive(call, createapplication.Place{Environment: f.place.Environment.ID, Server: at.Server.ID(), Destination: at.Record})
		return err
	})
	if err != nil {
		return archiveError(err)
	}
	f.created(app)
	err = c.Write(func(u *apiwrite.Unit) error {
		site, err := u.Load("application", "id=$1", app.ID())
		if err != nil {
			return err
		}
		if err := newresource.Call(c, u).Authorize("deploy", &apiwrite.Resource{Record: site, Project: f.place.Project.UUID, Environment: f.place.Environment.UUID}); err != nil {
			return err
		}
		store := sitearchive.New(u)
		store.Page = true
		_, result, err := store.Publish(site, c.Team.ID, id)
		if err == nil && phpvalue.Filled(result.UUID) {
			f.location = c.RouteURL("project.application.deployment.show", append(f.place.Params(), "application_uuid", app.UUID(), "deployment_uuid", result.UUID)...)
		}
		return err
	})
	return archiveError(err)
}

func archiveError(err error) error {
	if text, ok := createapplication.Refused(err); ok {
		return webshell.PlainText(text)
	}
	return err
}

func PrepareArchive(c *webauth.Context) (*webauth.Response, error) {
	if _, err := creating(c); err != nil {
		return nil, err
	}
	var upload sitearchive.Prepared
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		upload, err = sitearchive.New(u).PrepareS3(c.Team.ID)
		return err
	})
	if err != nil {
		return failedToast(c, archiveError(err), nil)
	}
	return c.JSON(http.StatusOK, inertia.P("upload_id", upload.UploadID, "url", upload.URL, "headers", []any{}, "expires_at", upload.Expires.Format("2006-01-02T15:04:05-07:00")))
}

// gitForm has the fields that the forms of all Git repositories send.
type gitForm struct {
	apiwrite.Input
	base    string
	publish any
}

func normalizedDirectory(text string) string {
	return "/" + strings.Trim(phpvalue.Trim(text), "/")
}

func (f *applicationForm) git() gitForm {
	g := gitForm{Input: apiwrite.Input{Map: apiwrite.M()}, base: normalizedDirectory(textOf(f.in, "base_directory"))}
	for _, key := range f.in.Keys() {
		g.Set(key, f.in.Get(key))
	}
	if directory := textOf(f.in, "publish_directory"); phpvalue.Filled(directory) {
		g.publish = normalizedDirectory(directory)
	}
	g.Set("base_directory", g.base)
	g.Set("publish_directory", g.publish)
	return g
}

// The rules of the API for the build pack and the port of a new application.
var (
	buildPackRule = apiwrite.F("build_pack", "required|string|"+application.BuildPacks)
	portRule      = apiwrite.F("port", "required|integer|between:1,65535")
)

// directoryRules check the paths that every Git form has.
func directoryRules() []apiwrite.FieldRules {
	return []apiwrite.FieldRules{apiwrite.F("docker_compose_location", apiwrite.RulesOf("filePathRules()")...),
		apiwrite.F("base_directory", apiwrite.RulesOf("directoryPathRules()")...), apiwrite.F("publish_directory", apiwrite.RulesOf("directoryPathRules()")...)}
}

func (g gitForm) attributes(name string, repository, branch any) *apiwrite.Map {
	return apiwrite.M("name", name, "git_repository", repository, "git_branch", branch, "build_pack", g.Get("build_pack"), "ports_exposes", g.Get("port"),
		"publish_directory", g.publish, "base_directory", g.base)
}

// buildPack adds the attributes of the selected build pack. withFile tells that the form lets the user select a Dockerfile.
func (g gitForm) buildPack(attributes *apiwrite.Map, withFile bool) error {
	switch pack := g.Get("build_pack"); pack {
	case "dockerfile", "dockerimage":
		attributes.Set("health_check_enabled", false)
		if pack != "dockerfile" || !withFile {
			return nil
		}
		file := strings.TrimLeft(phpvalue.Trim(textOf(g.Input, "selectedDockerfile")), "/")
		if file == "" {
			return nil
		}
		in := apiwrite.Input{Map: apiwrite.M("selectedDockerfile", "/"+file)}
		errs := in.Validate(apiwrite.Messages{"selectedDockerfile.regex": "The Dockerfile location must be a valid path starting with / and containing only alphanumeric characters, dots, hyphens, underscores, slashes, @, ~, and +."},
			apiwrite.F("selectedDockerfile", apiwrite.RulesOf("filePathRules()")...))
		if errs.Any() {
			return webauth.Errors(errs)
		}
		attributes.Set("dockerfile_location", "/"+file)
	case "dockercompose":
		attributes.Set("docker_compose_location", g.Get("docker_compose_location"))
	}
	return nil
}

func sourceAttributes(attributes *apiwrite.Map, source *apiwrite.Record) {
	if source != nil {
		attributes.Set("source_id", source.ID())
		attributes.Set("source_type", source.Model.Class)
	}
}

// persist saves the application, and then the variables of the example file that the user imports.
func (f *applicationForm) persist(static string, plan func(u *apiwrite.Unit, at createapplication.Place) (attributes *apiwrite.Map, rename func(string) (string, error), err error)) error {
	var app *apiwrite.Record
	err := f.c.Write(func(u *apiwrite.Unit) error {
		at, err := f.target(u)
		if err != nil {
			return err
		}
		attributes, rename, err := plan(u, at)
		if err != nil {
			return err
		}
		app, err = createapplication.Persist(newresource.Call(f.c, u), at, attributes, apiwrite.Bool(f.in.Get(static)), rename)
		return err
	})
	if err != nil {
		return err
	}
	f.created(app)
	return f.importVariables(app)
}

var importedKey = regexp.MustCompile(`(?i)^[A-Z_][A-Z0-9_]*\n?$`)

// importVariables runs after the application is saved: an invalid value keeps the application.
func (f *applicationForm) importVariables(app *apiwrite.Record) error {
	names, values := []string{}, apiwrite.M()
	if f.in.Boolean("envImported", false) && f.in.Text("flow") != "private-gitlab-app" && f.in.Text("flow") != "private-gitea-app" {
		switch sent := f.in.Get("envExampleVars").(type) {
		case *apiwrite.Map:
			values = sent
		case []any:
			for i, value := range sent {
				values.Set(strconv.Itoa(i), value)
			}
		}
		names = values.Keys()
	}
	if len(names) == 0 {
		return nil
	}
	in := apiwrite.Input{Map: apiwrite.M("variables", values)}
	if errs := in.Validate(nil, apiwrite.F("variables", "array"), apiwrite.F("variables.*", "nullable|string")); errs.Any() {
		return webauth.Errors(errs)
	}
	return f.c.Write(func(u *apiwrite.Unit) error {
		saved, err := u.Load("application", "id=$1", app.ID())
		if err != nil {
			return err
		}
		owner, err := envvars.OwnerOf(u, saved)
		if err != nil {
			return err
		}
		for _, name := range names {
			if !importedKey.MatchString(name) {
				continue
			}
			if _, err := owner.UpdateOrCreate(name, false, apiwrite.M("value", values.Get(name))); err != nil {
				return err
			}
		}
		return nil
	})
}

func (f *applicationForm) public() error {
	g := f.git()
	errs := g.Validate(apiwrite.Messages{"attributes.repository_url": "repository", "attributes.isStatic": "static"}, append([]apiwrite.FieldRules{
		apiwrite.F("repository_url", "required", "string", apiwrite.GitRepositoryURL(false)), portRule, apiwrite.F("isStatic", "required|boolean"),
		directoryRules()[2], buildPackRule, directoryRules()[1], directoryRules()[0]},
		apiwrite.F("git_branch", "required", "string", apiwrite.RuleFunc(apiwrite.GitBranch)))...)
	if errs.Any() {
		return webauth.Errors(errs)
	}
	var at publicURL
	err := f.c.Write(func(u *apiwrite.Unit) (err error) {
		at, err = parsePublic(u, g.Text("repository_url"))
		return err
	})
	if err != nil {
		return err
	}
	return f.persist("isStatic", func(u *apiwrite.Unit, _ createapplication.Place) (*apiwrite.Map, func(string) (string, error), error) {
		name, err := apiwrite.RandomName()
		if at.isGithub() {
			id, failed := apiwrite.NewPublicID()
			if err = failed; err == nil {
				name, err = application.NameOf(at.repository, g.Text("git_branch"), id)
			}
		}
		if err != nil {
			return nil, nil, err
		}
		attributes := g.attributes(name, at.repository, g.Get("git_branch"))
		sourceAttributes(attributes, at.github)
		return attributes, nil, g.buildPack(attributes, true)
	})
}

func (f *applicationForm) github() error {
	g := f.git()
	checked := apiwrite.Input{Map: apiwrite.M("selected_repository_owner", g.Get("owner"), "selected_repository_repo", g.Get("repository"), "selected_branch_name", g.Get("git_branch"),
		"docker_compose_location", g.Get("docker_compose_location"), "base_directory", g.base, "publish_directory", g.publish, "build_pack", g.Get("build_pack"), "port", g.Get("port"))}
	errs := checked.Validate(nil, append([]apiwrite.FieldRules{apiwrite.F("selected_repository_owner", "required", "string", `regex:/^[a-zA-Z0-9\-_]+$/`),
		apiwrite.F("selected_repository_repo", "required", "string", `regex:/^[a-zA-Z0-9\-_\.]+$/`),
		apiwrite.F("selected_branch_name", "required", "string", apiwrite.RuleFunc(apiwrite.GitBranch))}, append(directoryRules(), buildPackRule, portRule)...)...)
	if errs.Any() {
		return webshell.PlainText("Invalid repository data: " + errs.First())
	}
	owner, repository, branch := g.Text("owner"), g.Text("repository"), g.Text("git_branch")
	return f.persist("is_static", func(u *apiwrite.Unit, _ createapplication.Place) (*apiwrite.Map, func(string) (string, error), error) {
		source, err := findSource(f.c, u, "github", apiwrite.Int(f.in.Get("app_id")))
		if err != nil {
			return nil, nil, err
		}
		return g.ofApp(source, owner+"/"+repository, apiwrite.Trim(owner)+"/"+apiwrite.Trim(repository), branch, f.in.Get("repository_id"), true)
	})
}

// ofApp are the attributes of a repository that a Git App reads. The name gets the uuid of the application later.
func (g gitForm) ofApp(source *apiwrite.Record, named, repository, branch string, id any, withFile bool) (*apiwrite.Map, func(string) (string, error), error) {
	first, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, nil, err
	}
	rename := func(uuid string) (string, error) { return application.NameOf(named, branch, uuid) }
	name, err := rename(first)
	if err != nil {
		return nil, nil, err
	}
	attributes := g.attributes(name, repository, apiwrite.Trim(branch))
	attributes.Set("repository_project_id", apiwrite.Int(id))
	sourceAttributes(attributes, source)
	return attributes, rename, g.buildPack(attributes, withFile)
}

// provider creates an application from a GitLab or Gitea App.
func (f *applicationForm) provider(provider string) error {
	access, err := f.c.AccessTo(f.c.Team.ID)
	if err != nil {
		return err
	}
	if provider == "gitea" && !access.Allows("write", "", "", "") {
		return webauth.Forbidden
	}
	g := f.git()
	checked := apiwrite.Input{Map: apiwrite.M("selected_repository_path", g.Get("path"), "selected_branch_name", g.Get("git_branch"),
		"docker_compose_location", g.Get("docker_compose_location"), "base_directory", g.base, "publish_directory", g.publish, "build_pack", g.Get("build_pack"), "port", g.Get("port"))}
	errs := checked.Validate(nil, append([]apiwrite.FieldRules{apiwrite.F("selected_repository_path", "required|string"),
		apiwrite.F("selected_branch_name", "required", "string", apiwrite.RuleFunc(apiwrite.GitBranch))}, append(directoryRules(), buildPackRule, portRule)...)...)
	if errs.Any() {
		return webshell.PlainText("Invalid repository data: " + errs.First())
	}
	path, branch := g.Text("path"), g.Text("git_branch")
	return f.persist("is_static", func(u *apiwrite.Unit, _ createapplication.Place) (*apiwrite.Map, func(string) (string, error), error) {
		source, err := findSource(f.c, u, provider, apiwrite.Int(f.in.Get("app_id")))
		if err != nil {
			return nil, nil, err
		}
		return g.ofApp(source, path, path, branch, f.in.Get("repository_id"), false)
	})
}

func (f *applicationForm) deployKey() (*webauth.Response, error) {
	c, id := f.c, apiwrite.Int(f.in.Get("private_key_id"))
	err := c.Write(func(u *apiwrite.Unit) error {
		_, err := teamKey(c, u, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	g := f.git()
	errs := g.Validate(apiwrite.Messages{"attributes.repository_url": "Repository", "attributes.branch": "Branch", "attributes.port": "Port", "attributes.is_static": "Is static",
		"attributes.publish_directory": "Publish directory", "attributes.build_pack": "Build pack", "attributes.base_directory": "Base directory"},
		apiwrite.F("repository_url", "required", "string", apiwrite.GitRepositoryURL(false)), apiwrite.F("branch", "required", "string", apiwrite.RuleFunc(apiwrite.GitBranch)),
		portRule, apiwrite.F("is_static", "required|boolean"), directoryRules()[2], buildPackRule,
		directoryRules()[1], directoryRules()[0])
	if errs.Any() {
		return f.failed(errs, nil)
	}
	return f.answer(f.persist("is_static", func(u *apiwrite.Unit, _ createapplication.Place) (*apiwrite.Map, func(string) (string, error), error) {
		at, err := parseWithKey(u, g.Text("repository_url"))
		if err != nil {
			return nil, nil, err
		}
		call := newresource.Call(c, u)
		if err := application.UseTeamCredentials(call); err != nil {
			return nil, nil, err
		}
		if err := application.UseDeployKey(call, id); err != nil {
			return nil, nil, err
		}
		name, err := apiwrite.RandomName()
		if err != nil {
			return nil, nil, err
		}
		attributes := g.attributes(name, at.repository, g.Get("branch"))
		attributes.Set("private_key_id", id)
		sourceAttributes(attributes, at.github)
		return attributes, application.RandomNameOf, g.buildPack(attributes, true)
	}))
}

// parseWithKey is ResolveGitRepository::deployKeySource(): the repository in its SSH form, or a path at GitHub.
func parseWithKey(u *apiwrite.Unit, text string) (publicURL, error) {
	out := publicURL{repository: text}
	if err := validRepository(text); err != nil {
		return out, err
	}
	// An ssh:// URL keeps its port.
	if gitsource.HTTPSURL(text) != "" || strings.HasPrefix(text, "ssh://") {
		return out, nil
	}
	parsed, err := parseGitURL(text)
	if err != nil {
		return out, err
	}
	path := parsed.segment(1) + "/" + parsed.segment(2)
	if parsed.Host == "github.com" {
		out.host, out.repository = parsed.Host, path
		out.github, err = publicGithub(u)
		return out, err
	}
	if strings.HasPrefix(text, "http") {
		for strings.HasSuffix(path, ".git") {
			path = strings.TrimSuffix(path, ".git")
		}
		out.repository = "git@" + parsed.Host + ":" + path + ".git"
	}
	return out, nil
}
