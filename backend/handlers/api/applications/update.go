package applications

import (
	"errors"
	"html"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/createapplication"
	"app/internal/deployqueue"
	"app/internal/dns"
	"app/internal/domains"
	"app/internal/gitsource"
	"app/internal/loadcompose"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/models"
)

// change is one update request, in the order of its checks.
type change struct {
	c        *apiwrite.Call
	in       apiwrite.Input
	res      *apiwrite.Resource
	app      *application.Application
	settings *apiwrite.Map // The columns of application_settings in the request.

	pack                           string
	labelsWritable, changesDomains bool
	source                         *apiwrite.Record // The new git source.
	repository                     *gitsource.Resolved
	domains                        *php.Array // The new docker_compose_domains.
}

// Update is update_by_uuid().
func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	res, err := c.Find("application", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", res); err != nil {
		return nil, err
	}
	if err := checkArchiveFields(res.Record, in); err != nil {
		return nil, err
	}
	app, err := application.Open(c.Unit, res.Record)
	if err != nil {
		return nil, err
	}
	u := &change{c: c, in: in, res: res, app: app}
	if err := u.authorize(); err != nil {
		return nil, err
	}
	for _, check := range []func() error{u.checkFields, u.checkSource, u.checkRepository, u.checkCredentials, u.checkSettings, u.checkBasicAuth, u.checkDomains} {
		if err := check(); err != nil {
			return nil, err
		}
	}
	return u.save()
}

var archiveUnused = []string{"build_pack", "install_command", "build_command", "start_command", "base_directory", "publish_directory",
	"pre_deployment_command", "pre_deployment_command_container", "post_deployment_command", "post_deployment_command_container",
	"custom_docker_run_options", "custom_docker_build_options", "static_image"}

// checkArchiveFields is archiveSiteFieldsResponse(): it refuses the fields that an archive site does not use.
func checkArchiveFields(app *apiwrite.Record, in apiwrite.Input) error {
	if !apiwrite.Bool(app.Get("is_archive_source")) {
		return nil
	}
	errs := apiwrite.NewErrors()
	for _, field := range in.Keys() {
		if strings.HasPrefix(field, "git_") || strings.HasPrefix(field, "dockerfile") || slices.Contains(archiveUnused, field) {
			errs.Add(field, "Archive sites do not use this field.")
		}
	}
	if errs.Any() {
		return apiwrite.Invalid(errs)
	}
	return nil
}

func (u *change) authorize() error {
	in := u.in
	if in.Boolean("use_build_server", false) && !apiwrite.Bool(u.app.Settings.Get("is_build_server_enabled")) {
		if err := useBuildServers(u.c); err != nil {
			return err
		}
	}
	if in.Has("redact_all_env_values_in_logs") || in.Has("include_coolify_default_variables") {
		if err := u.c.Authorize("manageEnvironment", u.res); err != nil {
			return err
		}
	}
	if !apiwrite.Bool(in.Get("instant_deploy")) {
		return nil
	}
	if !u.c.P.HasAbility("deploy") {
		return apiwrite.FailMessage(http.StatusForbidden, missingDeploy)
	}
	return u.c.Authorize("deploy", u.res)
}

// checkFields validates the fields. The checks that read a field in detail
// reply before the validator does.
func (u *change) checkFields() error {
	in, app := u.in, u.app
	f := apiwrite.F
	rules := merge(application.RulesFor(app.Record),
		f("name", apiwrite.RulesOf("nameRules(required: false, nullable: false)")),
		f("github_app_uuid", "string"),
		f("gitea_app_uuid", "string"),
		f("dockerfile", "string"),
		f("description", apiwrite.RulesOf("descriptionRules()")),
		f("watch_paths", "string|nullable"),
	)
	rules = merge(rules, composeDomainRules()...)
	rules = merge(rules,
		f("custom_nginx_configuration", "string|nullable"),
		f("is_http_basic_auth_enabled", "boolean"),
		f("is_preview_deployments_enabled", "boolean|nullable"),
		f("http_basic_auth_username", "string"),
		f("http_basic_auth_password", "string|max:72"),
		f("include_source_commit_in_build", "boolean"),
		f("ports_exposes", "nullable", apiwrite.RulesOf("exposedPortsRules()")),
	)
	current := app.Get("git_repository")
	if in.Has("git_repository") && in.Get("git_repository") != current && in.Get("git_repository") == apiwrite.StripURLCredentials(app.Text("git_repository")) &&
		!u.c.P.CanReadResourceSecrets(u.res.Project, u.res.Environment, u.res.UUID()) {
		// The token cannot read the credentials of the URL, so it did not remove them.
		in.Set("git_repository", current)
	}
	if in.Get("git_repository") != current && !in.Has("gitea_app_uuid") {
		rules = merge(rules, f("git_repository", "string", apiwrite.GitRepositoryURL(true)))
	}
	messages := apiwrite.MessagesOf("combinedMessages()")
	maps.Copy(messages, composeDomainMessages)
	errs := in.Validate(messages, rules...)

	if value := in.Get("custom_nginx_configuration"); value != nil {
		text, err := encodedText("custom_nginx_configuration", value)
		if err != nil {
			return err
		}
		in.Set("custom_nginx_configuration", text)
	}
	if in.Has("dockerfile") {
		if apiwrite.Blank(app.Get("dockerfile")) {
			return apiwrite.InvalidField("dockerfile", "The dockerfile can only be updated for applications created from a Dockerfile.")
		}
		encoded, _ := in.Get("dockerfile").(string)
		text, err := encodedText("dockerfile", encoded)
		if err != nil || apiwrite.Blank(text) {
			return apiwrite.InvalidField("dockerfile", "The dockerfile should be base64 encoded.")
		}
		in.Set("dockerfile", text)
	}
	if (in.Has("http_basic_auth_username") || in.Has("is_http_basic_auth_enabled")) && in.Boolean("is_http_basic_auth_enabled", apiwrite.Bool(app.Get("is_http_basic_auth_enabled"))) {
		name := app.Text("http_basic_auth_username")
		if in.Has("http_basic_auth_username") {
			name = in.Text("http_basic_auth_username")
		}
		if err := app.Server.CheckBasicAuthUsername(name); err != nil {
			return err
		}
	}
	if err := checkData(u.c, in, app.Server, app.UUID()); err != nil {
		return err
	}
	if err := checkReplicas(in, app); err != nil {
		return err
	}
	rejectUnknown(errs, in, updateFields)
	if errs.Any() {
		return apiwrite.Invalid(errs)
	}
	return nil
}

// deployment is Application::deploymentType().
func (u *change) deployment() (string, error) {
	key := u.app.Raw("private_key_id")
	if key != nil && apiwrite.Int(key) > 0 {
		return "deploy_key", nil
	}
	if kind := u.sourceKind(); kind != "" && u.app.Raw("source_id") != nil {
		if found, err := u.c.Exists(sqltext.Name(apiwrite.ModelOf(kind).Table)+" WHERE id=$1", u.app.Raw("source_id")); err != nil || found {
			return "source", err
		}
	}
	if key != nil {
		return "deploy_key", nil
	}
	return "other", nil
}

func (u *change) sourceKind() string {
	for _, kind := range []string{"github_app", "gitlab_app", "gitea_app"} {
		if u.app.Raw("source_type") == apiwrite.ModelOf(kind).Class {
			return kind
		}
	}
	return ""
}

func (u *change) checkSource() error {
	in, app := u.in, u.app
	if in.Has("github_app_uuid") && in.Has("gitea_app_uuid") {
		return apiwrite.InvalidField("gitea_app_uuid", "Send only one of github_app_uuid or gitea_app_uuid.")
	}
	kind, label := "github_app", "Github App"
	if in.Has("gitea_app_uuid") {
		kind, label = "gitea_app", "Gitea App"
	}
	field := kind + "_uuid"
	if !in.Has(field) {
		return nil
	}
	deployment, err := u.deployment()
	if err != nil {
		return err
	}
	if app.Raw("build_pack") == "dockerimage" || !apiwrite.Blank(app.Get("dockerfile")) || deployment == "deploy_key" {
		return apiwrite.InvalidField(field, "The "+field+" can only be changed for applications deployed from a Git source or public repository.")
	}
	source, err := teamSource(u.c, kind, in.Text(field))
	if err != nil {
		return err
	}
	if source == nil {
		return apiwrite.NotFound(label)
	}
	client, err := gitsource.ForCall(u.c)
	if err != nil {
		return err
	}
	connected := false
	if kind == "github_app" {
		if github, err := client.Github(u.c.Ctx, source.ID()); err != nil {
			return err
		} else {
			connected = github.Connected()
		}
	} else if gitea, err := client.Gitea(u.c.Ctx, source.ID()); err != nil {
		return err
	} else {
		connected = gitea.Connected()
	}
	if !connected {
		return apiwrite.NotFound(label)
	}
	u.source = source
	if deployment == "source" && !u.changesSource() {
		return nil
	}
	return application.UseTeamCredentials(u.c)
}

func (u *change) changesSource() bool {
	return u.source != nil && (u.app.Raw("source_type") != u.source.Model.Class || apiwrite.Int(u.app.Raw("source_id")) != u.source.ID())
}

// checkRepository asks a private git source for the repository.
func (u *change) checkRepository() error {
	in := u.in
	kind, id := u.sourceKind(), apiwrite.Int(u.app.Raw("source_id"))
	if u.source != nil {
		kind, id = u.source.Model.Type, u.source.ID()
	} else {
		if !in.Has("git_repository") || in.Get("git_repository") == u.app.Get("git_repository") {
			return nil
		}
		deployment, err := u.deployment()
		if err == nil && deployment == "deploy_key" {
			return u.useKeyAddress()
		}
		if err != nil || deployment != "source" {
			return err
		}
	}
	repository := u.app.Text("git_repository")
	if in.Has("git_repository") {
		repository = in.Text("git_repository")
	}
	client, err := gitsource.ForCall(u.c)
	if err != nil {
		return err
	}
	var found gitsource.Resolved
	if kind == "github_app" {
		github, err := client.Github(u.c.Ctx, id)
		if err != nil || github.Public {
			return err
		}
		if found, err = client.ResolveGithub(u.c.Ctx, github, repository); err != nil {
			return sourceError(err)
		}
	} else {
		load := client.Gitlab
		if kind == "gitea_app" {
			load = client.Gitea
		}
		source, err := load(u.c.Ctx, id)
		if err != nil || source.Public {
			return err
		}
		if kind == "gitea_app" && !source.Connected() {
			return apiwrite.NotFound("Gitea App")
		}
		if found, err = client.ResolveOAuth(u.c.Ctx, source, repository); err != nil {
			return sourceError(err)
		}
	}
	u.repository = &found
	return nil
}

// useKeyAddress stores the SSH address of the new repository, because a deploy key cannot open an HTTPS URL.
func (u *change) useKeyAddress() error {
	address, err := createapplication.KeyAddress(u.in.Text("git_repository"))
	if refused, ok := errors.AsType[createapplication.RepositoryError](err); ok {
		return apiwrite.InvalidField("git_repository", string(refused))
	}
	if err == nil {
		u.in.Set("git_repository", address)
	}
	return err
}

func (u *change) checkCredentials() error {
	in := u.in
	if !in.Has("git_https_username") && !in.Has("git_https_password") {
		return nil
	}
	deployment, err := u.deployment()
	if err != nil {
		return err
	}
	if deployment != "other" {
		return apiwrite.InvalidField("git_https_password", "HTTPS credentials can only be used by applications that clone a repository without a Git source or deploy key.")
	}
	if in.Filled("git_https_username") && !in.Filled("git_https_password") && apiwrite.Blank(u.app.Get("git_https_password")) {
		return apiwrite.InvalidField("git_https_password", "The git_https_password is required with git_https_username.")
	}
	return nil
}

// checkSettings checks the names of containers and images.
func (u *change) checkSettings() error {
	c, in, app := u.c, u.in, u.app
	u.settings = settingsOf(in)
	u.pack = app.Text("build_pack")
	if in.Has("build_pack") {
		u.pack = in.Text("build_pack")
	}
	const managed = "is_container_label_readonly_enabled"
	u.labelsWritable = !apiwrite.Bool(app.Settings.Get(managed)) && !apiwrite.Bool(u.settings.Get(managed)) && u.pack != "dockercompose" && !in.Has("custom_labels")
	u.changesDomains = in.Has("domains") && phpvalue.OrEmpty(compose.NormalizeDomains(in.Text("domains"))) != phpvalue.OrEmpty(compose.NormalizeDomains(app.Text("fqdn")))
	if u.labelsWritable && u.changesDomains {
		return apiwrite.InvalidField("domains", writableLabelsMessage)
	}
	if err := checkPrefix(c, u.settings, app.Server.ID, app); err != nil {
		return err
	}
	requested, err := c.Load("application", "id=$1", app.ID())
	if err != nil {
		return err
	}
	if err := requested.Fill(in.Only("docker_registry_image_name", "build_pack").Map); err != nil {
		return err
	}
	if len(requested.Dirty()) > 0 {
		if err := application.CheckImageName(c, requested); err != nil {
			return err
		}
	}
	model, err := models.Of[models.Application](app.Record)
	if err != nil {
		return err
	}
	before, err := deployqueue.BuildPlanOf(c.Unit, model)
	if err != nil {
		return err
	}
	after := before
	after.Pack, after.Image = requested.Text("build_pack"), requested.Text("docker_registry_image_name")
	after.BuildServer = in.Boolean("use_build_server", before.BuildServer)
	if err := deployqueue.AuthorizeBuildPlan(c.Unit, &c.P, model.EnvironmentID, before, after); err != nil {
		return err
	}
	if err := checkInternalName(c, u.settings, app.Server.ID, app); err != nil {
		return err
	}
	if apiwrite.Bool(u.settings.Get("is_raw_compose_deployment_enabled")) && requested.Raw("build_pack") != "dockercompose" {
		return apiwrite.InvalidField("is_raw_compose_deployment_enabled", "Raw compose deployment can only be enabled for Docker Compose applications.")
	}
	changes := slices.ContainsFunc([]string{"is_http_basic_auth_enabled", "ip_allowlist", "is_raw_compose_deployment_enabled", "build_pack"}, in.Has)
	raw := apiwrite.Bool(app.Settings.Get("is_raw_compose_deployment_enabled"))
	if u.settings.Has("is_raw_compose_deployment_enabled") {
		raw = apiwrite.Bool(u.settings.Get("is_raw_compose_deployment_enabled"))
	}
	if changes && application.IgnoresProxyAccess(requested.Text("build_pack"), raw, apiwrite.Int(app.Get("compose_parsing_version"))) {
		allowlist := app.Text("ip_allowlist")
		if in.Has("ip_allowlist") {
			allowlist = apiwrite.String(in.Get("ip_allowlist"))
		}
		return application.CheckProxyAccess(in.Boolean("is_http_basic_auth_enabled", apiwrite.Bool(app.Get("is_http_basic_auth_enabled"))), allowlist)
	}
	return nil
}

func (u *change) checkBasicAuth() error {
	if !u.in.Boolean("is_http_basic_auth_enabled", false) || !apiwrite.Blank(u.app.Get("http_basic_auth_username")) && !apiwrite.Blank(u.app.Get("http_basic_auth_password")) {
		return nil
	}
	errs := apiwrite.M()
	for _, field := range []string{"http_basic_auth_username", "http_basic_auth_password"} {
		if apiwrite.Blank(u.in.Get(field)) {
			errs.Set(field, "The "+field+" is required.")
		}
	}
	if errs.Len() == 0 {
		return nil
	}
	return apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", "Validation failed.", "errors", errs))
}

const writableLabelsMessage = "Domains cannot be edited while container labels are writable. Set domains in the Labels section on General."

func (u *change) checkRedirect() error {
	in, app := u.in, u.app
	redirect := app.Text("redirect")
	if in.Has("redirect") {
		redirect = in.Text("redirect")
	}
	changed := redirect != app.Text("redirect")
	if redirect != "www" && redirect != "non-www" {
		return nil
	}
	if !changed && (!u.changesDomains || u.pack == "dockercompose") {
		return nil
	}
	if u.pack == "dockercompose" {
		return apiwrite.InvalidField("redirect", "Set the redirect direction per compose service.")
	}
	value := app.Text("fqdn")
	if in.Has("domains") {
		value = in.Text("domains")
	}
	base := compose.DomainList(&value)
	paired := domains.RedirectPairs(base)
	if len(paired) > len(base) {
		if u.labelsWritable {
			return apiwrite.InvalidField("redirect", writableLabelsMessage)
		}
		value = phpvalue.OrEmpty(compose.NormalizeDomains(strings.Join(paired, ",")))
		if errs := compose.DomainErrors(value); len(errs) > 0 {
			return apiwrite.Fail(422, apiwrite.M("message", "Validation failed.", "errors", apiwrite.M("domains", errs)))
		}
		if err := checkConflicts(u.c, paired[len(base):], app.UUID(), in.Boolean("force_domain_override", false)); err != nil {
			return err
		}
		in.Set("domains", value)
	}
	if changed {
		addresses, err := dns.ServerAddresses(u.c.Ctx, u.c.Tx, app.Server.ID)
		if err != nil {
			return err
		}
		if message := domains.MissingRedirectMessage(paired, addresses.Target); message != "" {
			return apiwrite.InvalidField("redirect", message)
		}
	}
	return nil
}

func (u *change) checkDomains() error {
	in, app := u.in, u.app
	if in.Has("domains") {
		if u.pack == "dockercompose" {
			return errDomainsOfCompose()
		}
		// checkData already validated these on servers with a proxy.
		if !app.Server.RunsProxy() {
			if err := checkApplicationDomains(u.c, in, app.UUID()); err != nil {
				return err
			}
		}
	}
	if err := u.checkRedirect(); err != nil {
		return err
	}
	if !in.Has("docker_compose_domains") {
		return nil
	}
	raw := app.Text("docker_compose_raw")
	if !apiwrite.Bool(raw) {
		return apiwrite.InvalidField("docker_compose_domains", "Cannot set docker_compose_domains without docker_compose_raw. Reload the compose file from the git repository first.")
	}
	items := composeDomainsOf(in)
	if err := checkComposeDomains(u.c, items, app.UUID(), "", in.Boolean("force_domain_override", false)); err != nil {
		return err
	}
	document, err := compose.ParseDocument(raw)
	if err != nil {
		return err
	}
	file, _ := document.(*php.Array)
	services, _ := file.Get("services").(*php.Array)
	stored, _ := php.DecodeJSON(app.Text("docker_compose_domains")).(*php.Array)
	u.domains = php.NewArray()
	for _, item := range items {
		if services.Get(item.name) == nil {
			continue
		}
		redirect := item.redirect
		if existing, ok := stored.Get(item.name).(*php.Array); ok && !item.redirects {
			redirect = existing.Get("redirect")
		}
		entry := php.Map("domain", item.domain)
		if slices.Contains([]any{"www", "non-www", "both"}, redirect) {
			entry.Set("redirect", redirect)
		}
		u.domains.Set(item.name, entry)
	}
	return nil
}

// save stores the change and starts what the request asks for.
func (u *change) save() (*apiwrite.Response, error) {
	c, app := u.c, u.app
	resource := dns.Of(c, app.Record)
	hostnames, err := resource.HostnamesByModel()
	if err != nil {
		return nil, err
	}
	before := apiwrite.M()
	for _, field := range app.Settings.Fields() {
		before.Set(field, app.Settings.Raw(field))
	}
	oldLocation, oldDirectory := composePath(app)
	previousPorts := mainPorts(app)
	changedPack := u.pack != app.Text("build_pack")
	if changedPack && u.pack != "nixpacks" && u.pack != "railpack" && !u.in.Has("is_static") {
		u.in.Set("is_static", false)
	}
	forcesHTTPS, err := u.saveSettings()
	if err != nil {
		return nil, err
	}
	changed := app.Changed // Eloquent keeps it when the next save has nothing to write.
	if err := u.fill(); err != nil {
		return nil, err
	}
	if !u.in.Has("custom_nginx_configuration") {
		spa := apiwrite.Bool(app.Settings.Get("is_spa"))
		changedSPA := spa != apiwrite.Bool(before.Get("is_spa"))
		if changedPack && u.pack == "static" || changedSPA {
			if err := app.Set("custom_nginx_configuration", application.NginxConfiguration(changedSPA && spa)); err != nil {
				return nil, err
			}
		}
	}
	if u.pack != "dockercompose" && slices.Contains(app.Dirty(), "fqdn") {
		if err := application.NormalizeApplicationDomains(app.Record); err != nil {
			return nil, err
		}
	}
	if u.routes(forcesHTTPS || previousPorts != mainPorts(app)) {
		if err := setLabels(app); err != nil {
			return nil, err
		}
	}
	if err := c.SaveWithoutAudit(app.Record); err != nil {
		return nil, err
	}
	location, directory := composePath(app)
	reload := false
	if u.pack == "dockercompose" && !apiwrite.Bool(app.Get("dockerfile")) && !apiwrite.Bool(app.Get("is_archive_source")) && (location != oldLocation || directory != oldDirectory) {
		reload = true
		if !c.P.HasAbility("deploy") {
			return nil, apiwrite.FailMessage(403, "Missing required permissions: deploy. Changing the Compose path loads the file from the repository on the server, so it needs a token with the deploy permission.")
		}
	}
	if len(app.Changed) == 0 {
		app.Changed = changed
	}
	if slices.Contains(app.Changed, "dockerfile") {
		if err := application.ReadHealthcheck(c.Unit, app.Record, app.Text("dockerfile"), false); err != nil {
			return nil, err
		}
	}
	if reload {
		fields := slices.Clone(app.Changed)
		old := app.Get("docker_compose_raw")
		service := c.Acting()
		cache, err := service.Cache()
		if err != nil || service.Remote == nil {
			return nil, apiwrite.InvalidField("docker_compose_location", "The Docker Compose file could not be loaded.")
		}
		redis, _ := cache.(remote.RedisCache)
		_, err = loadcompose.LoadInto(c.Ctx, &loadcompose.Deps{DB: service.DB, Remote: service.Remote, HTTP: service.HTTP, Write: service, Cache: redis}, app.Record, loadcompose.Options{Unit: c.Unit})
		if err != nil {
			text := regexp.MustCompile(`(<br\s*/?>)+`).ReplaceAllString(err.Error(), " ")
			return nil, apiwrite.InvalidField("docker_compose_location", html.UnescapeString(apiwrite.StripTags(text)))
		}
		if old != app.Get("docker_compose_raw") && !slices.Contains(fields, "docker_compose_raw") {
			fields = append(fields, "docker_compose_raw")
		}
		app.Changed = fields
	}
	if err := resource.QueueChanges(hostnames); err != nil {
		return nil, err
	}

	fields := []string{}
	for _, field := range app.Changed {
		if field != "created_at" && field != "updated_at" {
			fields = append(fields, field)
		}
	}
	for _, field := range app.Settings.Fields() {
		if field != "updated_at" && !apiwrite.LooseEqual(before.Get(field), app.Settings.Raw(field)) {
			fields = append(fields, field)
		}
	}
	if len(fields) > 0 {
		if err := audit(c, "updated", app.Record, "changed_fields", fields); err != nil {
			return nil, err
		}
	}
	if apiwrite.Bool(u.in.Get("instant_deploy")) {
		if skipped, err := deploy(c, app.Record, false); err != nil || skipped != nil {
			return skipped, err
		}
	}
	return apiwrite.JSON(http.StatusOK, apiwrite.M("uuid", app.UUID()))
}

// saveSettings stores the settings, and new labels when a setting changes them.
// It tells if the redirect to HTTPS changed.
func (u *change) saveSettings() (forcesHTTPS bool, err error) {
	c, in, settings := u.c, u.in, u.app.Settings
	for _, setting := range [][2]string{
		{"is_build_server_enabled", "use_build_server"}, {"use_build_secrets", "use_build_secrets"}, {"is_static", "is_static"}, {"is_spa", "is_spa"},
		{"is_auto_deploy_enabled", "is_auto_deploy_enabled"}, {"is_force_https_enabled", "is_force_https_enabled"},
		{"is_preview_deployments_enabled", "is_preview_deployments_enabled"}, {"connect_to_docker_network", "connect_to_docker_network"},
	} {
		value := in.Get(setting[1])
		if value == nil {
			continue
		}
		if err := settings.Set(setting[0], value); err != nil {
			return false, err
		}
		forcesHTTPS = forcesHTTPS || setting[0] == "is_force_https_enabled" && slices.Contains(settings.Dirty(), setting[0])
		if err := c.Save(settings); err != nil {
			return false, err
		}
	}
	for _, field := range []string{"is_container_label_escape_enabled", "is_preserve_repository_enabled", "include_source_commit_in_build"} {
		if in.Has(field) {
			if err := createapplication.SaveSetting(c, settings, field, in.Boolean(field, false)); err != nil {
				return false, err
			}
		}
	}
	if u.settings.Len() == 0 {
		return forcesHTTPS, nil
	}
	const managed = "is_container_label_readonly_enabled"
	wasManaged := apiwrite.Bool(settings.Get(managed))
	if err := settings.Fill(u.settings); err != nil {
		return false, err
	}
	if err := c.Save(settings); err != nil {
		return false, err
	}
	routes := slices.ContainsFunc([]string{"is_gzip_enabled", "is_stripprefix_enabled", "is_permanent_redirect_enabled", "traefik_certificate_resolver"}, u.settings.Has)
	if !apiwrite.Bool(settings.Get(managed)) || wasManaged && !routes {
		return forcesHTTPS, nil
	}
	return forcesHTTPS, saveLabels(c, u.app)
}

// fill sets the columns of the application.
func (u *change) fill() error {
	in, app := u.in, u.app
	columns := in.Only(columnFields...)
	columns.Delete("noindex_domains")
	columns.Delete("docker_compose_domains")
	if u.pack != app.Text("build_pack") {
		if u.pack == "static" && !in.Has("ports_exposes") {
			columns.Set("ports_exposes", "80")
		}
		if u.pack == "dockercompose" && !in.Has("docker_compose_location") && apiwrite.Blank(app.Get("docker_compose_location")) {
			columns.Set("docker_compose_location", "/docker-compose.yaml")
		}
	}
	if in.Has("domains") {
		columns.Set("fqdn", in.Get("domains"))
	}
	if err := app.Fill(columns.Map); err != nil {
		return err
	}
	if u.domains != nil && u.domains.Len() > 0 {
		overrides, _ := php.DecodeJSON(apiwrite.String(app.Raw("domain_port_overrides"))).(*php.Array)
		if err := storeComposeDomains(app.Record, u.domains, overrides); err != nil {
			return err
		}
	}
	if in.Has("git_https_password") && !in.Filled("git_https_password") {
		if err := app.Fill(apiwrite.M("git_https_password", nil, "git_https_username", nil)); err != nil {
			return err
		}
	}
	if u.changesSource() {
		if err := app.Fill(apiwrite.M("source_id", u.source.ID(), "source_type", u.source.Model.Class, "repository_project_id", nil)); err != nil {
			return err
		}
	}
	if u.repository != nil {
		if err := app.Fill(apiwrite.M("git_repository", u.repository.Path, "repository_project_id", u.repository.ID)); err != nil {
			return err
		}
	}
	if !in.Has("noindex_domains") {
		return nil
	}
	// The flags stay only for domains that the application has now.
	list, _ := in.Get("noindex_domains").([]any)
	return app.SetNoindexDomains(list)
}

// PHP compares the static integer port strictly with the list of string ports.
func mainPorts(app *application.Application) any {
	if apiwrite.Bool(app.Settings.Get("is_static")) {
		return 80
	}
	return app.Raw("ports_exposes")
}

// routes tells if the change needs new proxy labels.
func (u *change) routes(proxyChanged bool) bool {
	if !apiwrite.Bool(u.app.Settings.Get("is_container_label_readonly_enabled")) || !u.app.Server.RunsProxy() {
		return false
	}
	return proxyChanged || slices.ContainsFunc([]string{"domains", "noindex_domains", "is_http_basic_auth_enabled", "http_basic_auth_username", "http_basic_auth_password",
		"http_basic_auth_hash_algorithm", "http_basic_auth_bcrypt_cost", "http_basic_auth_argon2id_memory_cost", "http_basic_auth_argon2id_time_cost"}, u.in.Has) ||
		slices.ContainsFunc(u.app.Dirty(), func(field string) bool {
			return slices.Contains([]string{"fqdn", "ip_allowlist", "redirect", "replicas", "load_balancer_strategy", "is_sticky_session_enabled", "sticky_session_cookie_name", "sticky_session_max_age"}, field)
		})
}

func composePath(app *application.Application) (string, string) {
	location := app.Text("docker_compose_location")
	if !apiwrite.Bool(location) {
		location = "/docker-compose.yaml"
	}
	return location, strings.TrimRight(app.Text("base_directory"), "/")
}
