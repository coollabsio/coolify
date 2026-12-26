package apiwriteapps

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/apiwritetags"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/deployqueue"
	"app/internal/dns"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/phpvalue"
)

// Kind is the $type of create_application().
type Kind string

const (
	Public     Kind = "public"
	GithubApp  Kind = "private-gh-app"
	GiteaApp   Kind = "private-gitea-app"
	DeployKey  Kind = "private-deploy-key"
	Dockerfile Kind = "dockerfile"
	Image      Kind = "dockerimage"
)

// clones tells if the application has a git repository.
func (k Kind) clones() bool { return k != Dockerfile && k != Image }

const missingDeploy = "Missing required permissions: deploy"

// creation is one create request, in the order of its checks.
type creation struct {
	c        *apiwrite.Call
	in       apiwrite.Input
	kind     Kind
	force    bool
	tags     []string
	settings *apiwrite.Map // The columns of application_settings in the request.

	environment *apiwrite.Resource
	destination *apiwrite.Record
	server      *application.Server
}

// Create is create_application() for one kind.
func Create(kind Kind) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		if fields, err := c.All(); err == nil && apiwrite.Bool(fields.Get("instant_deploy")) && !c.P.HasAbility("deploy") {
			return nil, apiwrite.FailMessage(403, missingDeploy)
		}
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		r := &creation{c: c, in: in, kind: kind, force: in.Boolean("force_domain_override", false)}
		if err := r.checkRequest(); err != nil {
			return nil, err
		}
		if err := r.findPlace(); err != nil {
			return nil, err
		}
		if err := r.checkPlace(); err != nil {
			return nil, err
		}
		// The checks below drop the fields that are no columns of the application.
		request := in.Only(in.Keys()...)
		app, err := r.build()
		if err != nil {
			return nil, err
		}
		return r.save(app, request)
	}
}

func (r *creation) checkRequest() error {
	in := r.in
	errs := in.Validate(apiwrite.APIMessages(apiwrite.MessagesOf("combinedMessages()")),
		apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false, nullable: false)")),
		apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")),
		apiwrite.F("project_uuid", "string|required"),
		apiwrite.F("environment_name", "string|nullable"),
		apiwrite.F("environment_uuid", "string|nullable"),
		apiwrite.F("server_uuid", "string|required"),
		apiwrite.F("destination_uuid", "string"),
		apiwrite.F("is_http_basic_auth_enabled", "boolean"),
		apiwrite.F("http_basic_auth_username", "string|nullable"),
		apiwrite.F("http_basic_auth_password", "string|nullable|max:72"),
		apiwrite.F("autogenerate_domain", "boolean"),
		apiwrite.F("tags", "array|nullable"),
		apiwrite.F("tags.*", "string|min:2"),
	)
	rejectUnknown(errs, in, createFields)
	if errs.Any() {
		return apiwrite.Invalid(errs)
	}
	if r.kind != Public && (in.Has("git_https_username") || in.Has("git_https_password")) {
		return apiwrite.InvalidField("git_https_password", "HTTPS credentials can only be used with a public or custom Git host repository (POST /applications/public).")
	}
	if in.Filled("docker_compose_raw") {
		source, ok := in.Get("docker_compose_raw").(string)
		if !ok {
			return apiwrite.InvalidField("docker_compose_raw", "The docker_compose_raw field must be a string.")
		}
		if err := compose.Validate(source); err != nil {
			return apiwrite.InvalidField("docker_compose_raw", err.Error())
		}
	}
	if err := r.checkTags(); err != nil {
		return err
	}
	if apiwrite.Blank(in.Get("environment_uuid")) && apiwrite.Blank(in.Get("environment_name")) {
		return apiwrite.FailMessage(422, "You need to provide at least one of environment_name or environment_uuid.")
	}
	normalizeDomains(in)
	r.settings = settingsOf(in)
	if apiwrite.Bool(r.settings.Get("is_raw_compose_deployment_enabled")) && r.buildPack() != "dockercompose" {
		return apiwrite.InvalidField("is_raw_compose_deployment_enabled", "Raw compose deployment can only be enabled for Docker Compose applications.")
	}
	if value := in.Get("custom_nginx_configuration"); value != nil {
		text, err := encodedText("custom_nginx_configuration", value)
		if err != nil {
			return err
		}
		in.Set("custom_nginx_configuration", text)
	}
	return nil
}

func rejectUnknown(errs *apiwrite.Errors, in apiwrite.Input, fields []string) {
	for _, field := range in.Keys() {
		switch {
		case slices.Contains(fields, field), slices.Contains(settingFields, field):
		case field == "fqdn":
			errs.Add(field, "Use the domains field to set application URLs.")
		default:
			errs.Add(field, "This field is not allowed.")
		}
	}
}

func normalizeDomains(in apiwrite.Input) {
	domains, ok := in.Get("domains").(string)
	if !ok {
		return
	}
	in.Set("domains", nil)
	if normalized := compose.NormalizeDomains(domains); normalized != nil {
		in.Set("domains", *normalized)
	}
}

// buildPack is the build pack that the application gets.
func (r *creation) buildPack() any {
	if r.kind.clones() {
		return r.in.Get("build_pack")
	}
	return string(r.kind)
}

func (r *creation) checkTags() error {
	if !r.in.Has("tags") {
		return nil
	}
	if r.in.Get("tags") == nil {
		return errors.New("PHP cannot normalize null tags")
	}
	r.tags = apiwritetags.Normalize(r.in.Get("tags"), nil)
	if slices.ContainsFunc(r.tags, func(name string) bool { return utf8.RuneCountInString(name) < 2 }) {
		return apiwrite.InvalidField("tags", "Each tag name must be at least 2 characters after sanitization.")
	}
	existing, err := r.c.List("tag", "id", "team_id=$1 AND name=ANY($2)", r.c.P.TeamID, r.tags)
	if err != nil {
		return err
	}
	if len(existing) < len(r.tags) {
		return r.c.AuthorizeTeam("write", "")
	}
	return nil
}

func (r *creation) findPlace() error {
	c, in := r.c, r.in
	var err error
	if r.environment, err = findEnvironment(c, in); err != nil {
		return err
	}
	server, err := c.Find("server", in.Text("server_uuid"))
	if err != nil {
		return err
	}
	if err := c.Authorize("placeResource", server); err != nil {
		return err
	}
	if in.Boolean("use_build_server", false) {
		if err := useBuildServers(c); err != nil {
			return err
		}
	}
	if err := authorizeBuildPlan(c, r.environment.ID(), apiwrite.String(r.buildPack()), in.Text("docker_registry_image_name"), server.ID()); err != nil {
		return err
	}
	destinations, err := r.findDestinations(server.ID())
	switch {
	case err != nil:
		return err
	case len(destinations) == 1:
		r.destination = destinations[0]
		return nil
	case !in.Has("destination_uuid"):
		return errSeveralDestinations()
	}
	return r.pickDestination(destinations, []string{wrongDestination})
}

// findEnvironment finds the environment of a new application by its name and
// then by its uuid.
func findEnvironment(c *apiwrite.Call, in apiwrite.Input) (*apiwrite.Resource, error) {
	project, err := c.Find("project", in.Text("project_uuid"))
	if err != nil {
		return nil, err
	}
	for _, by := range []string{"name", "uuid"} {
		value := in.Get("environment_" + by)
		if value == nil {
			continue
		}
		found, err := c.Load("environment", "project_id=$1 AND "+by+"=$2", project.ID(), apiwrite.String(value))
		if err != nil {
			return nil, err
		}
		if found == nil {
			continue
		}
		// An environment outside the grants gives the same reply as a missing one.
		if environment, err := c.Find("environment", found.UUID()); err == nil {
			return environment, c.Authorize("update", environment)
		}
	}
	return nil, apiwrite.NotFound("Environment")
}

// findDestinations loads the server, which must run resources, and its destinations.
func (r *creation) findDestinations(server int64) ([]*apiwrite.Record, error) {
	var err error
	if r.server, err = application.LoadServer(r.c.Unit, server); err != nil {
		return nil, err
	}
	if r.server.Build {
		return nil, apiwrite.InvalidField("server_uuid", "The specified server is configured as a build server and cannot host resources.")
	}
	var destinations []*apiwrite.Record
	for _, kind := range []string{"standalone_docker", "swarm_docker"} {
		list, err := r.c.List(kind, "id", "server_id=$1", server)
		if err != nil {
			return nil, err
		}
		destinations = append(destinations, list...)
	}
	if len(destinations) == 0 {
		return nil, apiwrite.FailMessage(400, "Server has no destinations.")
	}
	return destinations, nil
}

func errSeveralDestinations() error {
	return apiwrite.FailMessage(400, "Server has multiple destinations and you do not set destination_uuid.")
}

const wrongDestination = "Provided destination_uuid does not belong to the specified server."

// pickDestination takes the destination of the request. message is the error of the field.
func (r *creation) pickDestination(destinations []*apiwrite.Record, message any) error {
	i := slices.IndexFunc(destinations, func(d *apiwrite.Record) bool { return d.UUID() == r.in.Text("destination_uuid") })
	if i < 0 {
		return apiwrite.Fail(422, apiwrite.M("message", "Validation failed.", "errors", apiwrite.M("destination_uuid", message)))
	}
	r.destination = destinations[i]
	return nil
}

func useBuildServers(c *apiwrite.Call) error {
	return c.AuthorizeTeam("write", deployqueue.UseBuildServersMessage)
}

// authorizeBuildPlan checks a new application on a server that only deploys. useBuildServers checks its setting.
func authorizeBuildPlan(c *apiwrite.Call, environment int64, pack, image string, server int64) error {
	return deployqueue.AuthorizeBuildPlan(c.Unit, &c.P, environment, deployqueue.BuildPlan{}, deployqueue.BuildPlan{Pack: pack, Image: image, Servers: []int64{server}})
}

func useTeamCredentials(c *apiwrite.Call) error {
	return c.AuthorizeTeam("write", "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.")
}

// checkPlace checks what depends on the server of the new application.
func (r *creation) checkPlace() error {
	if err := checkNames(r.c, r.settings, r.server.ID); err != nil {
		return err
	}
	requested, settings := r.c.New("application"), r.c.New("application_setting")
	requested.SetRaw("build_pack", r.buildPack())
	for _, field := range []string{"ports_mappings", "custom_docker_run_options"} {
		if err := requested.Set(field, r.in.Get(field)); err != nil {
			return err
		}
	}
	if err := setAll(settings, r.settings); err != nil {
		return err
	}
	return checkReplicas(r.in, application.Join(r.c.Unit, requested, settings, r.destination, r.server))
}

// setAll assigns settings. A mutator would save the application.
func setAll(settings *apiwrite.Record, values *apiwrite.Map) error { return settings.Fill(values) }

// build validates the fields of the kind and fills an unsaved application.
func (r *creation) build() (*apiwrite.Record, error) {
	in := r.in
	compositions := in.Get("build_pack") == "dockercompose"
	rules, messages := sharedRules(nil), apiwrite.APIMessages(nil)
	ports := apiwrite.F("ports_exposes", "nullable", apiwrite.RulesOf("exposedPortsRules()"))
	switch r.kind {
	case Public, DeployKey:
		repository := apiwrite.F("git_repository", "string|required", apiwrite.GitRepositoryURL(false))
		branch := apiwrite.F("git_branch", "string|required", apiwrite.GitBranch)
		pack := apiwrite.F("build_pack", "required|"+buildPacks)
		if r.kind == Public && compositions {
			ports = apiwrite.F("ports_exposes", "string")
			in.Set("ports_exposes", "80")
		}
		rules = merge(rules, repository, branch, pack, ports)
		if r.kind == DeployKey {
			rules = merge(rules, apiwrite.F("private_key_uuid", "string|required"), apiwrite.F("watch_paths", "string|nullable"))
		}
	case GithubApp, GiteaApp:
		rules = merge(rules, apiwrite.F("git_repository", "string|required"), apiwrite.F("git_branch", "string|required", apiwrite.GitBranch),
			apiwrite.F("build_pack", "required|"+buildPacks), ports, apiwrite.F(r.sourceField(), "string|required"), apiwrite.F("watch_paths", "string|nullable"))
	case Dockerfile:
		rules = merge(rules, apiwrite.F("dockerfile", "string|required"))
	case Image:
		rules = merge(rules, apiwrite.F("docker_registry_image_name", "required|string|max:255", apiwrite.DockerImageFormatWithVariables),
			apiwrite.F("docker_registry_image_tag", apiwrite.RulesOf("dockerImageTagRules()")), ports)
	}
	if r.kind.clones() {
		rules, messages = merge(rules, composeDomainRules()...), composeDomainMessages
	}
	if errs := in.Validate(messages, rules...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if r.kind.clones() && compositions && in.Has("domains") {
		return nil, errDomainsOfCompose()
	}
	if !in.Has("name") {
		name, err := r.defaultName()
		if err != nil {
			return nil, err
		}
		in.Set("name", name)
	}
	if r.kind.clones() && compositions {
		in.Set("ports_exposes", "80")
	}
	if err := checkData(r.c, in, r.server, ""); err != nil {
		return nil, err
	}

	attributes := apiwrite.M()
	switch r.kind {
	case GithubApp, GiteaApp:
		if err := useTeamCredentials(r.c); err != nil {
			return nil, err
		}
		source, err := r.source()
		if err != nil {
			return nil, err
		}
		attributes = source
	case DeployKey:
		key, err := r.deployKey()
		if err != nil {
			return nil, err
		}
		attributes.Set("private_key_id", key)
	case Dockerfile:
		text, err := encodedText("dockerfile", in.Get("dockerfile"))
		if err != nil {
			return nil, err
		}
		attributes = apiwrite.M("ports_exposes", exposedPort(text), "build_pack", "dockerfile", "dockerfile", text)
		if in.Filled("ports_exposes") {
			attributes.Set("ports_exposes", in.Get("ports_exposes"))
		}
	case Image:
		image := in.Text("docker_registry_image_name")
		if tag := in.Text("docker_registry_image_tag"); apiwrite.Bool(tag) {
			image += ":" + tag
		}
		name, tag := splitImage(image)
		in.Set("docker_registry_image_name", name)
		in.Set("docker_registry_image_tag", tag)
		attributes.Set("build_pack", "dockerimage")
	}

	app := r.c.New("application")
	for _, field := range columnFields {
		if field == "docker_compose_domains" && in.Get(field) != nil {
			if r.kind.clones() && len(composeDomainsOf(in)) > 0 {
				continue // setComposeDomains stores them.
			}
			return nil, errors.New("PHP cannot store a list in docker_compose_domains")
		}
		if in.Has(field) {
			if err := app.Set(field, in.Get(field)); err != nil {
				return nil, err
			}
		}
	}
	if r.kind.clones() {
		if err := r.setComposeDomains(app); err != nil {
			return nil, err
		}
	} else {
		attributes.Set("git_repository", "coollabsio/coolify")
		attributes.Set("git_branch", "main")
	}
	if r.kind == Public {
		if err := r.setPublicRepository(app); err != nil {
			return nil, err
		}
	}
	if err := app.Set("fqdn", in.Get("domains")); err != nil {
		return nil, err
	}
	if err := app.Fill(attributes); err != nil {
		return nil, err
	}
	err := app.Fill(apiwrite.M("destination_id", r.destination.ID(), "destination_type", r.destination.Model.Class, "environment_id", r.environment.ID()))
	if err == nil && r.kind != Image {
		err = application.CheckImageName(r.c, app)
	}
	return app, err
}

func errDomainsOfCompose() error {
	return apiwrite.InvalidField("domains", "The domains field cannot be used for dockercompose applications. Use docker_compose_domains instead to set domains for individual services.")
}

func (r *creation) sourceField() string {
	if r.kind == GithubApp {
		return "github_app_uuid"
	}
	return "gitea_app_uuid"
}

func (r *creation) defaultName() (string, error) {
	if r.kind.clones() {
		return applicationName(r.in.Text("git_repository"), r.in.Text("git_branch"))
	}
	id, err := apiwrite.NewPublicID()
	if r.kind == Image {
		return "docker-image-" + id, err
	}
	return "dockerfile-" + id, err
}

func (r *creation) deployKey() (int64, error) {
	key, err := r.c.Load("private_key", "team_id=$1 AND uuid=$2", r.c.P.TeamID, r.in.Text("private_key_uuid"))
	if err != nil {
		return 0, err
	}
	if key == nil {
		return 0, apiwrite.NotFound("Private Key")
	}
	if err := useTeamCredentials(r.c); err != nil {
		return 0, err
	}
	ofCoolify, err := r.c.Exists("servers WHERE private_key_id=$1 AND deleted_at IS NULL AND (id=0 OR ip='host.docker.internal')", key.ID())
	if err != nil {
		return 0, err
	}
	if ofCoolify || key.ID() == 0 {
		return key.ID(), r.c.AuthorizeAdmin("Only an admin can use the private key of the server that runs Coolify as a deploy key.")
	}
	return key.ID(), nil
}

func (r *creation) setPublicRepository(app *apiwrite.Record) error {
	repository := app.Text("git_repository")
	if secure := gitsource.HTTPSURL(repository); secure != "" {
		repository = secure
		if err := app.Set("git_repository", secure); err != nil {
			return err
		}
	}
	parts, _ := phpvalue.ParseURL(repository)
	if strings.EqualFold(parts.Scheme, "git") {
		return errors.New("PHP cannot read a git:// URL here: Spatie\\Url allows only http, https, mailto and tel")
	}
	onGithub := parts.Host == "github.com"
	if r.in.Filled("git_https_password") {
		if onGithub {
			return apiwrite.InvalidField("git_https_password", "HTTPS credentials are not used for github.com. Use a GitHub App (POST /applications/private-github-app) for a private GitHub repository.")
		}
	} else if r.in.Filled("git_https_username") {
		return apiwrite.InvalidField("git_https_password", "The git_https_password is required with git_https_username.")
	}
	if !onGithub {
		return nil
	}
	return app.Fill(apiwrite.M("source_type", apiwrite.ModelOf("github_app").Class, "source_id", 0, "git_repository", githubPath(parts.Path)))
}

// save stores the application with the settings of the request, and starts what
// the request asks for.
func (r *creation) save(app *apiwrite.Record, request apiwrite.Input) (*apiwrite.Response, error) {
	c := r.c
	if err := c.Save(app); err != nil {
		return nil, err
	}
	settings, err := c.Load("application_setting", "application_id=$1", app.ID())
	if err != nil {
		return nil, err
	}
	if r.settings.Len() > 0 {
		if err := settings.Fill(r.settings); err != nil {
			return nil, err
		}
		if err := c.Save(settings); err != nil {
			return nil, err
		}
	}
	if r.kind != Public {
		if err := r.generateDomain(app, request); err != nil {
			return nil, err
		}
	}
	single := [][2]string{
		{"is_auto_deploy_enabled"}, {"is_force_https_enabled"}, {"is_preview_deployments_enabled"}, {"connect_to_docker_network"},
		{"is_build_server_enabled", "use_build_server"}, {"use_build_secrets"},
	}
	if r.kind.clones() {
		single = append([][2]string{{"is_static"}, {"is_spa"}}, single...)
	}
	for _, setting := range single {
		field := setting[1]
		if field == "" {
			field = setting[0]
		}
		if value := request.Get(field); value != nil {
			if err := saveSetting(c, settings, setting[0], value); err != nil {
				return nil, err
			}
		}
	}
	if err := saveSetting(c, settings, "is_container_label_escape_enabled", request.Boolean("is_container_label_escape_enabled", true)); err != nil {
		return nil, err
	}
	if r.kind.clones() {
		if err := saveSetting(c, settings, "is_preserve_repository_enabled", request.Boolean("is_preserve_repository_enabled", false)); err != nil {
			return nil, err
		}
	}
	if r.kind == Public {
		if err := r.generateDomain(app, request); err != nil {
			return nil, err
		}
	}
	// The defaults of the new row.
	if err := c.Refresh(settings); err != nil {
		return nil, err
	}
	if apiwrite.Bool(settings.Get("is_container_label_readonly_enabled")) {
		if err := saveLabels(c, application.Join(c.Unit, app, settings, r.destination, r.server)); err != nil {
			return nil, err
		}
	}
	if len(r.tags) > 0 {
		if err := apiwritetags.AttachNames(c, &apiwrite.Resource{Record: app}, r.tags); err != nil {
			return nil, err
		}
	}
	if _, err := dnsOf(c, app).QueueAutomatic(nil); err != nil {
		return nil, err
	}
	if err := application.MarkConfigurationApplied(c.Unit, app); err != nil {
		return nil, err
	}
	instantDeploy := apiwrite.Bool(request.Get("instant_deploy"))
	if instantDeploy {
		if skipped, err := deploy(c, app, true); err != nil || skipped != nil {
			return skipped, err
		}
	} else if r.kind.clones() && app.Raw("build_pack") == "dockercompose" {
		loadComposeFile(c, app)
	}
	if err := audit(c, "created", app, "application_type", string(r.kind), "build_pack", app.Get("build_pack"), "instant_deploy", instantDeploy); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("domains", app.Get("fqdn"), "uuid", app.UUID()))
}

// generateDomain reads the defaults of the new row, and gives the application a
// domain of its server when the request has none.
func (r *creation) generateDomain(app *apiwrite.Record, request apiwrite.Input) error {
	if err := r.c.Refresh(app); err != nil {
		return err
	}
	if !request.Boolean("autogenerate_domain", true) || request.Get("build_pack") == "dockercompose" || !apiwrite.Blank(request.Get("domains")) {
		return nil
	}
	if err := app.Set("fqdn", r.server.GenerateURL(app.UUID())); err != nil {
		return err
	}
	return r.c.Save(app)
}

func saveSetting(c *apiwrite.Call, settings *apiwrite.Record, field string, value any) error {
	if err := settings.Set(field, value); err != nil {
		return err
	}
	return c.Save(settings)
}

func saveLabels(c *apiwrite.Call, app *application.Application) error {
	if err := setLabels(app); err != nil {
		return err
	}
	return c.Save(app.Record)
}

func setLabels(app *application.Application) error {
	labels, err := app.Labels()
	if err != nil {
		return err
	}
	return app.SetObject("custom_labels", labels)
}

func dnsOf(c *apiwrite.Call, app *apiwrite.Record) *dns.Resource {
	return dns.New(c.Unit).Resource(app, c.P.TeamID, c.P.Allows("write", "", "", ""))
}

func loadComposeFile(c *apiwrite.Call, app *apiwrite.Record) {
	c.Dispatch(handoff.Job{Class: `App\Actions\Application\LoadComposeFile`, Args: handoff.Args{"application": handoff.Model("Application", app.ID())}})
}

// deploy queues a deployment. Its response is the reply for a skipped one.
func deploy(c *apiwrite.Call, app *apiwrite.Record, skipLimits bool) (*apiwrite.Response, error) {
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	result, err := deployqueue.Queue(c.Unit, deployqueue.Request{Application: app, UUID: id, SkipLimits: skipLimits, API: true})
	if err != nil || result.Status != deployqueue.StatusSkipped {
		return nil, err
	}
	return apiwrite.Message(200, result.Message)
}
