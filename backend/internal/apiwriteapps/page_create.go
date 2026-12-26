package apiwriteapps

import (
	"errors"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/sitearchive"
)

// Place is where a page creates an application.
type Place struct {
	Environment, Server int64
	Destination         *apiwrite.Record
}

func (p Place) attributes() *apiwrite.Map {
	return apiwrite.M("environment_id", p.Environment, "destination_id", p.Destination.ID(), "destination_type", p.Destination.Model.Class)
}

// Persist is PersistNewApplication without its environment variables. rename gives the name for the uuid of the application;
// nil keeps the name of the attributes.
func Persist(c *apiwrite.Call, at Place, attributes *apiwrite.Map, static any, rename func(uuid string) (string, error)) (*apiwrite.Record, error) {
	app, err := create(c, at, attributes)
	if err != nil {
		return nil, err
	}
	if static != nil {
		settings, err := c.Load("application_setting", "application_id=$1", app.ID())
		if err != nil {
			return nil, err
		}
		if err := saveSetting(c, settings, "is_static", static); err != nil {
			return nil, err
		}
	}
	server, err := application.LoadServer(c.Unit, at.Server)
	if err != nil {
		return nil, err
	}
	if err := app.Set("fqdn", server.GenerateURL(app.UUID())); err != nil {
		return nil, err
	}
	if rename != nil {
		name, err := rename(app.UUID())
		if err != nil {
			return nil, err
		}
		if err := app.Set("name", name); err != nil {
			return nil, err
		}
	}
	if err := c.Save(app); err != nil {
		return nil, err
	}
	_, err = dnsOf(c, app).QueueAutomatic(nil)
	return app, err
}

func create(c *apiwrite.Call, at Place, attributes *apiwrite.Map) (*apiwrite.Record, error) {
	if err := authorizeBuildPlan(c, at.Environment, apiwrite.String(attributes.Get("build_pack")), apiwrite.String(attributes.Get("docker_registry_image_name")), at.Server); err != nil {
		return nil, err
	}
	place := at.attributes()
	for _, name := range place.Keys() {
		attributes.Set(name, place.Get(name))
	}
	return c.Create("application", attributes)
}

// named makes the names of CreateDockerfileApplication and CreateDockerImageApplication.
func named(prefix string) (first string, rename func(string) (string, error), err error) {
	id, err := apiwrite.NewPublicID()
	return prefix + id, func(uuid string) (string, error) { return prefix + uuid, nil }, err
}

// CreateDockerfile is CreateDockerfileApplication.
func CreateDockerfile(c *apiwrite.Call, at Place, dockerfile string) (*apiwrite.Record, error) {
	port := exposedPort(dockerfile)
	if port == "0" {
		port = "80"
	}
	name, rename, err := named("dockerfile-")
	if err != nil {
		return nil, err
	}
	app, err := Persist(c, at, apiwrite.M("name", name, "repository_project_id", 0, "git_repository", "coollabsio/coolify", "git_branch", "main",
		"build_pack", "dockerfile", "dockerfile", dockerfile, "ports_exposes", port, "health_check_enabled", false,
		"source_id", 0, "source_type", apiwrite.ModelOf("github_app").Class), nil, rename)
	if err != nil {
		return nil, err
	}
	return app, application.ReadHealthcheck(c.Unit, app, dockerfile, true)
}

// CreateImage is CreateDockerImageApplication. The digest wins over the tag.
func CreateImage(c *apiwrite.Call, at Place, name, tag, digest string) (*apiwrite.Record, error) {
	switch {
	case apiwrite.Bool(digest):
		name += "@sha256:" + strings.TrimSpace(digest)
	case apiwrite.Bool(tag):
		name += ":" + tag
	default:
		name += ":latest"
	}
	image, version := splitImage(name)
	if strings.HasSuffix(image, "@sha256") {
		version = "sha256-" + version
	}
	first, rename, err := named("docker-image-")
	if err != nil {
		return nil, err
	}
	return Persist(c, at, apiwrite.M("name", first, "repository_project_id", 0, "git_repository", "coollabsio/coolify", "git_branch", "main",
		"build_pack", "dockerimage", "ports_exposes", 80, "docker_registry_image_name", image, "docker_registry_image_tag", version,
		"health_check_enabled", false), nil, rename)
}

// SplitReference is CreateDockerImageApplication::splitReference(): a pasted reference fills the other empty fields.
func SplitReference(name, tag, digest string) (string, string, string) {
	if !apiwrite.Bool(name) || apiwrite.Bool(tag) || apiwrite.Bool(digest) || !strings.ContainsAny(name, ":@") {
		return name, tag, digest
	}
	image, version := splitImage(name)
	if bare, hashed := strings.CutSuffix(image, "@sha256"); hashed {
		return bare, "", version
	}
	if image == name {
		return name, tag, digest
	}
	return image, version, ""
}

// CreateArchive is CreateStaticArchiveApplication for an upload that the caller verified. It does not deploy.
func CreateArchive(c *apiwrite.Call, at Place) (*apiwrite.Record, error) {
	server, err := application.LoadServer(c.Unit, at.Server)
	if err != nil {
		return nil, err
	}
	environment, err := c.Load("environment", "id=$1", at.Environment)
	if err != nil {
		return nil, err
	}
	r := &creation{c: c, in: apiwrite.Input{Map: apiwrite.M()}, environment: &apiwrite.Resource{Record: environment}, destination: at.Destination, server: server}
	return r.createArchiveSite(nil)
}

// Refused gives the message of an archive that StaticSiteArchive does not accept.
func Refused(err error) (message string, ok bool) {
	reason, ok := errors.AsType[*sitearchive.Refused](err)
	if !ok {
		return "", false
	}
	return reason.Message, true
}

// NameOf is generate_application_name().
func NameOf(repository, branch, id string) (string, error) {
	repository = repository[strings.LastIndexByte(repository, '/')+1:]
	name := notInName.ReplaceAllString(Kebab(repository+":"+branch+"-"+id), "")
	if name == "" || name == "0" || utf8.RuneCountInString(name) < 3 {
		return RandomNameOf(id)
	}
	return name, nil
}

// RandomNameOf is generate_random_name($id).
func RandomNameOf(id string) (string, error) {
	name, err := apiwrite.RandomName()
	if err != nil {
		return "", err
	}
	return Kebab(name[:strings.LastIndexByte(name, '-')+1] + id), nil
}

// UseTeamCredentials is Gate::authorize('useTeamCredentials').
func UseTeamCredentials(c *apiwrite.Call) error { return useTeamCredentials(c) }

// UseDeployKey is PrivateKeyPolicy::useAsDeployKey() for a key of the current team.
func UseDeployKey(c *apiwrite.Call, key int64) error {
	ofCoolify, err := c.Exists("servers WHERE private_key_id=$1 AND deleted_at IS NULL AND (id=0 OR ip='host.docker.internal')", key)
	if err != nil {
		return err
	}
	if ofCoolify || key == 0 {
		return c.AuthorizeAdmin("Only an admin can use the private key of the server that runs Coolify as a deploy key.")
	}
	return nil
}

// GithubPath is the owner and the name of the repository in the path of a GitHub address.
func GithubPath(path string) string { return githubPath(path) }
