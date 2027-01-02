package resources

import (
	"cmp"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/deployqueue"
	"app/internal/dns"
	"app/internal/domains"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/stopping"
	"app/internal/webauth"
	"app/models"
)

// The actions of the general form of an application.
var (
	SaveApplication = applicationAction(func(e *applicationEditor) error {
		return e.submit(e.Form().Boolean("forceSaveDomains", false))
	})
	InstantSaveApplication = applicationAction(func(e *applicationEditor) error {
		return e.instantSave(e.Form().Boolean("confirmManagedLabels", false))
	})
	ChangeBuildPack = applicationAction((*applicationEditor).changeBuildPack)
	GenerateNginx   = applicationAction(func(e *applicationEditor) error {
		in := e.Form()
		if err := invalid(in.Validate(nil, apiwrite.F("type", "required|string|in:static,spa"))); err != nil {
			return err
		}
		if err := e.EnsurePassword(e.Input.String("password")); err != nil {
			return err
		}
		return e.generateNginx(in.Get("type") == "spa")
	})
	ResetLabels     = applicationAction(func(e *applicationEditor) error { return e.resetLabels(true) })
	LoadComposeFile = applicationAction(func(e *applicationEditor) error {
		_, err := e.loadCompose(true, nil, nil)
		return err
	})
)

// The fields of the form in the order of the checks, with the column that each one changes.
var (
	formTexts = [][2]string{{"name", "name"}, {"description", "description"}, {"installCommand", "install_command"}, {"buildCommand", "build_command"},
		{"startCommand", "start_command"}, {"buildPack", "build_pack"}, {"staticImage", "static_image"}, {"baseDirectory", "base_directory"},
		{"publishDirectory", "publish_directory"}, {"portsExposes", "ports_exposes"}, {"portsMappings", "ports_mappings"},
		{"customNetworkAliases", "custom_network_aliases"}, {"dockerfile", "dockerfile"}, {"dockerfileLocation", "dockerfile_location"},
		{"dockerfileTargetBuild", "dockerfile_target_build"}, {"dockerRegistryImageName", "docker_registry_image_name"},
		{"dockerRegistryImageTag", "docker_registry_image_tag"}, {"dockerComposeLocation", "docker_compose_location"},
		{"dockerComposeCustomStartCommand", "docker_compose_custom_start_command"}, {"dockerComposeCustomBuildCommand", "docker_compose_custom_build_command"},
		{"customLabels", ""}, {"customDockerRunOptions", "custom_docker_run_options"}, {"customDockerBuildOptions", "custom_docker_build_options"},
		{"preDeploymentCommand", "pre_deployment_command"}, {"preDeploymentCommandContainer", "pre_deployment_command_container"},
		{"postDeploymentCommand", "post_deployment_command"}, {"postDeploymentCommandContainer", "post_deployment_command_container"},
		{"customNginxConfiguration", "custom_nginx_configuration"}, {"httpBasicAuthUsername", "http_basic_auth_username"},
		{"httpBasicAuthPassword", "http_basic_auth_password"}, {"httpBasicAuthHashAlgorithm", "http_basic_auth_hash_algorithm"},
		{"ipAllowlist", "ip_allowlist"}, {"watchPaths", "watch_paths"}}
	formFlags = [][2]string{{"isHttpBasicAuthEnabled", ""}, {"isStatic", "is_static"}, {"isSpa", "is_spa"}, {"isBuildServerEnabled", "is_build_server_enabled"},
		{"isPreserveRepositoryEnabled", "is_preserve_repository_enabled"}, {"isContainerLabelEscapeEnabled", "is_container_label_escape_enabled"},
		{"isContainerLabelReadonlyEnabled", "is_container_label_readonly_enabled"}}
	formNumbers = [][2]string{{"httpBasicAuthBcryptCost", "http_basic_auth_bcrypt_cost"}, {"httpBasicAuthArgon2idMemoryCost", "http_basic_auth_argon2id_memory_cost"},
		{"httpBasicAuthArgon2idTimeCost", "http_basic_auth_argon2id_time_cost"}}
)

// applicationEditor is SaveApplicationGeneralSettings. values has what the form
// shows after the action, also when the action refuses them.
type applicationEditor struct {
	*Page
	host      *Host
	server    *application.Server
	values    apiwrite.Input
	toasts    []Toast
	errors    inertia.Props
	conflicts any
	lost      []string
	saved     bool

	fqdn any // The domains of the form. They are nil for a Compose application, because its services have the domains.
	// The place of the Compose file before the request, or after its last load.
	composeLocation any
	serviceDomains  *php.Array // The domains of the services. The names have underscores for dots and dashes.
	services        *php.Array // The parsed Compose file, or nil before the first use.
}

func applicationAction(fn func(*applicationEditor) error) func(*Page) (*webauth.Response, error) {
	return func(p *Page) (*webauth.Response, error) {
		e := &applicationEditor{Page: p, values: apiwrite.Input{Map: apiwrite.M()}, errors: inertia.Props{}, lost: []string{}}
		if err := e.open(); err != nil {
			return nil, err
		}
		if err := fn(e); err != nil {
			return nil, err
		}
		form := inertia.Props{}
		for _, name := range e.values.Keys() {
			if name != "dockerCompose" {
				form = append(form, inertia.Prop{Name: name, Value: e.values.Get(name)})
			}
		}
		return Toasts(p.Context, inertia.P("form", form, "fieldErrors", e.errors, "domainConflicts", e.conflicts,
			"labelHostsLostOnManagedLabels", e.lost, "networkingSaved", e.saved), e.toasts...)
	}
}

// open reads the application and the submitted form.
func (e *applicationEditor) open() error {
	in := e.Form()
	rules := []apiwrite.FieldRules{apiwrite.F("form", "required|array")}
	for _, field := range formTexts {
		rules = append(rules, apiwrite.F("form."+field[0], "present|nullable|string"))
	}
	for _, field := range formFlags {
		rules = append(rules, apiwrite.F("form."+field[0], "required|boolean"))
	}
	for _, field := range formNumbers {
		rules = append(rules, apiwrite.F("form."+field[0], "required|integer"))
	}
	if err := invalid(in.Validate(nil, rules...)); err != nil {
		return err
	}
	form, _ := in.Get("form").(*apiwrite.Map)
	var err error
	if e.host, err = e.destinationHost(); err != nil {
		return err
	}
	if e.host == nil {
		return &webauth.Abort{Status: http.StatusInternalServerError, Message: string(errNoServer)}
	}
	loaded, err := e.app()
	if err != nil {
		return err
	}
	if settings, err := e.Settings(); err != nil || settings == nil {
		return cmp.Or(err, errors.New("the application has no settings"))
	}
	e.server = loaded.Server
	if err := e.read(); err != nil {
		return err
	}
	if composePack(e.Record) {
		e.fqdn = nil
	}
	e.composeLocation = e.Record.Get("docker_compose_location")
	e.serviceDomains = compose.FormDomains(e.Record.Text("docker_compose_domains"))
	for _, field := range formTexts {
		e.values.Set(field[0], form.Get(field[0]))
	}
	for _, field := range formFlags {
		e.values.Set(field[0], apiwrite.Bool(form.Get(field[0])))
	}
	for _, field := range formNumbers {
		e.values.Set(field[0], apiwrite.Int(form.Get(field[0])))
	}
	return nil
}

// read is syncFromModel().
func (e *applicationEditor) read() error {
	settings, err := e.Settings()
	if err != nil {
		return err
	}
	labels, err := e.storedLabels()
	if err != nil {
		return err
	}
	form, err := e.applicationForm(settings, labels, e.server.SupportsArgon2id())
	if err != nil {
		return err
	}
	for _, field := range form {
		e.values.Set(field.Name, field.Value)
	}
	e.fqdn = e.Record.Get("fqdn")
	return nil
}

// refresh is $application->refresh().
func (e *applicationEditor) refresh() error {
	e.settings = nil
	return e.Unit.Refresh(e.Record)
}

func (e *applicationEditor) toast(kind, title, text string) {
	e.toasts = append(e.toasts, Toast{kind, title, text})
}

// message is the text of an exception that errorToast() shows.
func message(err error) (string, bool) {
	if text, ok := thrown(err); ok {
		return text, true
	}
	return summary(err)
}

// refused shows an error of PHP as a toast. The model loses the changes that are not saved. A failure stays an error.
func (e *applicationEditor) refused(err error, read bool) error {
	if err == nil {
		return nil
	}
	text, ok := message(err)
	if !ok {
		return err
	}
	if err := e.refresh(); err != nil {
		return err
	}
	if read {
		if err := e.read(); err != nil {
			return err
		}
	}
	e.toast("error", "Error", text)
	return nil
}

const unsafeCommand = " contains invalid characters. Allowed: alphanumerics, && / || chaining, balanced quotes, globs (*, ?), !, and safe path/arg chars. Blocked: bare &, bare |, ;, $, backtick, (, ), <, >, \\, newlines."

var generalMessages = func() apiwrite.Messages {
	out := apiwrite.MessagesOf("combinedMessages()", "filePathMessages()", "portMappingMessages()")
	for key, text := range map[string]string{
		"dockerComposeLocation.regex":           "The Docker Compose location must be a valid path starting with / and containing only alphanumeric characters, dots, hyphens, underscores, slashes, @, ~, and +.",
		"baseDirectory.regex":                   "The base directory must be a valid path starting with / and containing only safe characters.",
		"publishDirectory.regex":                "The publish directory must be a valid path starting with / and containing only safe characters.",
		"dockerfileTargetBuild.regex":           "The Dockerfile target build must contain only alphanumeric characters, dots, hyphens, and underscores.",
		"dockerComposeCustomStartCommand.regex": "The Docker Compose start command" + unsafeCommand,
		"dockerComposeCustomBuildCommand.regex": "The Docker Compose build command" + unsafeCommand,
		"customDockerRunOptions.regex":          "The custom Docker run options" + strings.Replace(unsafeCommand, "contains", "contain", 1),
		"installCommand.regex":                  "The install command" + unsafeCommand,
		"buildCommand.regex":                    "The build command" + unsafeCommand,
		"startCommand.regex":                    "The start command" + unsafeCommand,
		"preDeploymentCommandContainer.regex":   "The pre-deployment command container name must contain only alphanumeric characters, dots, hyphens, and underscores.",
		"postDeploymentCommandContainer.regex":  "The post-deployment command container name must contain only alphanumeric characters, dots, hyphens, and underscores.",
		"name.required":                         "The Name field is required.",
		"gitRepository.required":                "The Git Repository field is required.",
		"gitBranch.required":                    "The Git Branch field is required.",
		"buildPack.required":                    "The Build Pack field is required.",
		"staticImage.required":                  "The Static Image field is required.",
		"baseDirectory.required":                "The Base Directory field is required.",
		"portsExposes.regex":                    "Ports exposes must be a comma-separated list of port numbers (e.g. 3000,3001).",
		"httpBasicAuthUsername.required":        "The Username field is required for HTTP basic authentication.",
		"httpBasicAuthPassword.required":        "The Password field is required for HTTP basic authentication.",
		"redirect.required":                     "The Redirect setting is required.",
		"redirect.string":                       "The Redirect setting must be a string.",
	} {
		out[key] = text
	}
	for field, name := range map[string]string{
		"fqdn": "FQDN", "gitRepository": "Git repository", "gitBranch": "Git branch", "gitCommitSha": "Git commit SHA", "installCommand": "Install command",
		"buildCommand": "Build command", "startCommand": "Start command", "buildPack": "Build pack", "staticImage": "Static image", "baseDirectory": "Base directory",
		"publishDirectory": "Publish directory", "portsExposes": "Ports exposes", "portsMappings": "Ports mappings", "dockerfile": "Dockerfile",
		"dockerRegistryImageName": "Docker registry image name", "dockerRegistryImageTag": "Docker registry image tag", "dockerfileLocation": "Dockerfile location",
		"dockerComposeLocation": "Docker compose location", "customLabels": "Custom labels", "dockerfileTargetBuild": "Dockerfile target build",
		"customDockerRunOptions": "Custom docker run commands", "customDockerBuildOptions": "Custom Docker build options",
		"customNetworkAliases": "Custom docker network aliases", "dockerComposeCustomStartCommand": "Docker compose custom start command",
		"dockerComposeCustomBuildCommand": "Docker compose custom build command", "customNginxConfiguration": "Custom Nginx configuration", "watchPaths": "Watch paths",
		"redirect": "Redirect",
	} {
		out["attributes."+field] = name
	}
	return out
}()

// validate is ValidateApplicationGeneralSettings. The git source and the redirect come from the database.
func (e *applicationEditor) validate() error {
	f, call := apiwrite.F, apiwrite.RulesOf
	in := apiwrite.Input{Map: apiwrite.M("gitRepository", e.Record.Get("git_repository"), "gitBranch", e.Record.Get("git_branch"),
		"gitCommitSha", e.Record.Get("git_commit_sha"), "redirect", e.Record.Get("redirect"))}
	for _, name := range e.values.Keys() {
		in.Set(name, e.values.Get(name))
	}
	names := apiwrite.M()
	for _, name := range e.serviceDomains.StringKeys() {
		if entry := e.serviceDomains.Array(name); entry != nil {
			names.Set(name, apiwrite.M("domain", entry.Get("domain")))
		}
	}
	in.Set("parsedServiceDomains", names)
	// A command that did not change stays valid.
	command := func(field, column string) apiwrite.FieldRules {
		if in.Text(field) == e.Record.Text(column) {
			return f(field, "nullable")
		}
		return f(field, call("shellSafeCommandRules()")...)
	}
	credential := "string|nullable"
	if e.flag("isHttpBasicAuthEnabled") {
		credential = "required|" + credential
	}
	return invalid(in.Validate(generalMessages,
		f("name", call("nameRules()")...), f("description", call("descriptionRules()")...),
		f("parsedServiceDomains.*.domain", call("applicationDomainRules()")...),
		f("gitRepository", "required"), f("gitBranch", "required|string", apiwrite.GitBranch),
		f("gitCommitSha", "nullable|string", `regex:/^[a-zA-Z0-9][a-zA-Z0-9._\-\/]*$/`),
		command("installCommand", "install_command"), command("buildCommand", "build_command"), command("startCommand", "start_command"),
		f("buildPack", "required"), f("staticImage", "required|in:nginx:alpine"),
		f("baseDirectory", append([]any{"required"}, call("directoryPathRules()")[1:]...)...), f("publishDirectory", call("directoryPathRules()")...),
		f("portsExposes", append([]any{"nullable"}, call("exposedPortsRules()")...)...), f("portsMappings", call("portMappingRules()")...),
		f("dockerRegistryImageName", call("dockerImageNameRules()")...), f("dockerRegistryImageTag", call("dockerImageTagRules()")...),
		f("dockerfileLocation", call("filePathRules()")...), f("dockerComposeLocation", call("filePathRules()")...),
		f("dockerfileTargetBuild", call("dockerTargetRules()")...),
		f("dockerComposeCustomStartCommand", call("shellSafeCommandRules()")...), f("dockerComposeCustomBuildCommand", call("shellSafeCommandRules()")...),
		f("customDockerRunOptions", call("shellSafeCommandRules(2000)")...), f("customDockerBuildOptions", "nullable|string", apiwrite.ValidDockerBuildOptions),
		f("preDeploymentCommandContainer", append([]any{"nullable"}, call("containerNameRules()")...)...),
		f("postDeploymentCommandContainer", append([]any{"nullable"}, call("containerNameRules()")...)...),
		f("httpBasicAuthUsername", credential), f("httpBasicAuthPassword", credential+"|max:72"),
		f("httpBasicAuthHashAlgorithm", "required|in:bcrypt,argon2id"), f("httpBasicAuthBcryptCost", "required|integer|min:4|max:14"),
		f("httpBasicAuthArgon2idMemoryCost", "required|integer|min:8192|max:262144"), f("httpBasicAuthArgon2idTimeCost", "required|integer|min:1|max:12"),
		f("ipAllowlist", "nullable|string", apiwrite.IPAllowlist), f("redirect", "string|required")))
}

// fill is syncToModel(): it checks the values, saves the settings and changes the application without a save.
func (e *applicationEditor) fill() error {
	if err := e.validate(); err != nil {
		return err
	}
	settings, err := e.Settings()
	if err != nil {
		return err
	}
	if e.flag("isHttpBasicAuthEnabled") {
		if err := e.server.CheckBasicAuthUsername(e.values.Text("httpBasicAuthUsername")); err != nil {
			reply, _ := apiwrite.Failure(err)
			return webauth.Refusal(replyText(reply))
		}
	}
	if e.values.Get("httpBasicAuthHashAlgorithm") == "argon2id" && !e.server.SupportsArgon2id() {
		return webauth.Refusal("Argon2id needs a server that runs the Caddy proxy, version 2.11 or newer.")
	}
	if e.flag("isBuildServerEnabled") && !settings.IsBuildServerEnabled && !e.Access.Allows("write", "", "", "") {
		return webauth.Refusal(deployqueue.UseBuildServersMessage)
	}
	app, err := models.Of[models.Application](e.Record)
	if err != nil {
		return err
	}
	before, err := deployqueue.BuildPlanOf(e.Unit, app)
	if err != nil {
		return err
	}
	after := before
	after.Pack, after.Image, after.BuildServer = e.values.Text("buildPack"), e.values.Text("dockerRegistryImageName"), e.flag("isBuildServerEnabled")
	if err := deployqueue.AuthorizeBuildPlan(e.Unit, e.Unit.Principal(), app.EnvironmentID, before, after); apiwrite.IsDenied(err) {
		return webauth.Refusal(deployqueue.UseBuildServersMessage)
	} else if err != nil {
		return err
	}
	for _, field := range slices.Concat(formTexts, formNumbers) {
		value := e.values.Get(field[0])
		switch field[0] {
		case "customLabels":
			continue
		case "customDockerBuildOptions":
			if value = strings.TrimSpace(apiwrite.String(value)); value == "" {
				value = nil
			}
		}
		if err := e.set(e.Record, field[1], value); err != nil {
			return err
		}
	}
	if err := e.set(e.Record, "fqdn", e.fqdn, "docker_compose_raw", e.values.Get("dockerComposeRaw")); err != nil {
		return err
	}
	if err := e.set(e.Record, "is_http_basic_auth_enabled", e.values.Get("isHttpBasicAuthEnabled"), "custom_labels", encodedLabels(e.values.Get("customLabels"))); err != nil {
		return err
	}
	dirty := e.Record.Dirty()
	if (slices.Contains(dirty, "build_pack") || slices.Contains(dirty, "is_http_basic_auth_enabled") || slices.Contains(dirty, "ip_allowlist")) &&
		application.IgnoresProxyAccess(e.Record.Text("build_pack"), settings.IsRawComposeDeploymentEnabled, apiwrite.Int(e.Record.Get("compose_parsing_version"))) {
		if err := application.CheckProxyAccess(apiwrite.Bool(e.Record.Get("is_http_basic_auth_enabled")), e.Record.Text("ip_allowlist")); err != nil {
			reply, ok := apiwrite.Failure(err)
			if !ok {
				return err
			}
			return webauth.Refusal(replyText(reply))
		}
	}
	if slices.Contains(dirty, "docker_registry_image_name") || slices.Contains(dirty, "build_pack") {
		if err := application.CheckImageName(e.call(), e.Record); err != nil {
			reply, ok := apiwrite.Failure(err)
			if !ok {
				return err
			}
			errs := apiwrite.NewErrors()
			errs.Add("dockerRegistryImageName", replyText(reply))
			e.errors = inertia.P("dockerRegistryImageName", replyText(reply))
			return webauth.Errors(errs)
		}
	}
	return e.fillSettings()
}

func (e *applicationEditor) fillSettings() error {
	pairs := []any{}
	for _, field := range formFlags[1:] {
		pairs = append(pairs, field[1], e.values.Get(field[0]))
	}
	return e.SaveSettings(pairs...)
}

// replyText is the message of a refused API request: that of its first field, or its own.
func replyText(reply *apiwrite.Response) string {
	body, _ := reply.Body.(*apiwrite.Map)
	if fields, ok := body.Get("errors").(*apiwrite.Errors); ok {
		return fields.First()
	}
	return apiwrite.String(body.Get("message"))
}

func encodedLabels(labels any) any {
	if labels == nil {
		return nil
	}
	return base64.StdEncoding.EncodeToString([]byte(apiwrite.String(labels)))
}

func (e *applicationEditor) flag(name string) bool { return e.values.Get(name) == true }

// resetLabels is resetDefaultLabels(): Coolify writes the labels when it manages them, or on request. Like PHP, it goes on
// after a refusal.
func (e *applicationEditor) resetLabels(manual bool) error {
	if !manual && !e.flag("isContainerLabelReadonlyEnabled") {
		return nil
	}
	err := e.writeLabels()
	text, refused := message(err)
	if !refused {
		return err
	}
	e.toast("error", "Error", text)
	return nil
}

func (e *applicationEditor) writeLabels() error {
	if err := e.generateLabels(); err != nil {
		return err
	}
	if err := e.reload(); err != nil {
		return err
	}
	if e.values.Get("buildPack") != "dockercompose" || apiwrite.Blank(e.Record.Raw("docker_compose_raw")) {
		return nil
	}
	services, err := e.parseCompose()
	if err != nil {
		return err
	}
	e.services = services
	return e.reloadDomains()
}

func (e *applicationEditor) reload() error {
	if err := e.refresh(); err != nil {
		return err
	}
	return e.read()
}

func (e *applicationEditor) reloadDomains() error {
	if err := e.reload(); err != nil {
		return err
	}
	e.serviceDomains = compose.FormDomains(e.Record.Text("docker_compose_domains"))
	return nil
}

// resource is the application for the changes of its DNS records.
func (e *applicationEditor) resource() *dns.Resource {
	return dns.New(e.Unit).Resource(e.Record, e.TeamID, e.Access.Allows("write", "", "", ""))
}

func (e *applicationEditor) submit(force bool) error {
	stored, err := e.Unit.Load("application", "id=$1", e.Record.ID())
	if err != nil {
		return err
	}
	hostnames, err := dns.New(e.Unit).Resource(stored, e.TeamID, e.Access.Allows("write", "", "", "")).HostnamesByModel()
	if err != nil {
		return err
	}
	e.errors = inertia.Props{}
	for _, name := range []string{"portsExposes", "portsMappings"} {
		if text := e.values.Text(name); text != "" {
			text = strings.TrimSpace(strings.ReplaceAll(text, " ", ""))
			if e.values.Set(name, text); name == "portsExposes" && !apiwrite.Bool(text) {
				e.values.Set(name, nil)
			}
		}
	}
	if err := e.validate(); err != nil {
		return e.refused(err, true)
	}
	settings, err := e.Settings()
	if err != nil {
		return err
	}
	ports, escaped, domains := e.Record.Get("ports_exposes"), settings.IsContainerLabelEscapeEnabled, apiwrite.String(e.fqdn)
	directory, location := e.Record.Get("base_directory"), e.composeLocation
	warned := slices.ContainsFunc(strings.Split(domains, ","), func(domain string) bool {
		return strings.Contains(domain, "https") && strings.Contains(domain, "sslip")
	})
	if warned {
		e.toast("warning", "Warning", "Your configuration is saved, but sslip domain with https is <span class='dark:text-red-500 text-red-500 font-bold'>NOT</span> recommended, because Let's Encrypt servers with this public domain are rate limited (SSL certificate validation will fail). <br><br>Use your own domain instead.")
	}
	if err := e.fill(); err != nil {
		if _, wrong := summary(err); wrong {
			// The form keeps the typed values, so that the user can correct them.
			return e.refresh()
		}
		return e.refused(err, true)
	}
	if slices.Contains(e.Record.Dirty(), "dockerfile") {
		if err := application.ReadHealthcheck(e.Unit, e.Record, e.Record.Text("dockerfile"), false); err != nil {
			return err
		}
	}
	if clear, err := e.checkDomains(domains, force); err != nil || !clear {
		return err
	}
	if err := e.trimPaths(); err != nil {
		return err
	}
	if e.values.Get("buildPack") == "dockercompose" && (location != e.values.Get("dockerComposeLocation") || directory != e.values.Get("baseDirectory")) {
		loaded, err := e.loadCompose(false, directory, location)
		if err != nil {
			return err
		}
		if !loaded {
			e.values.Set("baseDirectory", directory)
			e.values.Set("dockerComposeLocation", location)
			return e.refresh()
		}
	}
	return e.store(ports, escaped, hostnames, warned, force)
}

func (e *applicationEditor) trimPaths() error {
	for _, field := range [][2]string{{"baseDirectory", "base_directory"}, {"publishDirectory", "publish_directory"}} {
		if path := e.values.Text(field[0]); apiwrite.Bool(path) && path != "/" {
			path = strings.TrimRight(path, "/")
			e.values.Set(field[0], path)
			if err := e.set(e.Record, field[1], path); err != nil {
				return err
			}
		}
	}
	return nil
}

// store saves the checked form.
func (e *applicationEditor) store(ports, escaped any, hostnames map[dns.Key][]string, warned, force bool) error {
	if err := e.save(e.Record); err != nil {
		return e.refused(err, true)
	}
	if err := e.afterSave(ports, escaped, force); err != nil || e.conflicts != nil {
		return e.refused(err, true)
	}
	if err := e.refresh(); err != nil {
		return err
	}
	if err := e.resource().QueueChanges(hostnames); err != nil {
		return err
	}
	if err := e.read(); err != nil {
		return err
	}
	e.saved = true
	if !warned {
		e.toast("success", "Success", "Application settings updated!")
	}
	return nil
}

// afterSave writes the labels and the values that follow from others.
func (e *applicationEditor) afterSave(ports, escaped any, force bool) error {
	settings, err := e.Settings()
	if err != nil {
		return err
	}
	if !apiwrite.Bool(e.values.Get("customLabels")) && e.host.Proxy != "NONE" && !settings.IsContainerLabelReadonlyEnabled {
		if err := e.generateLabels(); err != nil {
			return err
		}
		labels, err := e.storedLabels()
		if err != nil {
			return err
		}
		e.values.Set("customLabels", labels)
	}
	if ports != e.values.Get("portsExposes") || escaped != e.values.Get("isContainerLabelEscapeEnabled") {
		if err := e.resetLabels(false); err != nil {
			return err
		}
	}
	if e.values.Get("buildPack") == "dockerimage" {
		rules := append([]any{"required"}, apiwrite.RulesOf("dockerImageNameRules()")[1:]...)
		if err := invalid(e.values.Validate(generalMessages, apiwrite.F("dockerRegistryImageName", rules...))); err != nil {
			return err
		}
	}
	if dockerfile := e.values.Text("dockerfile"); apiwrite.Bool(dockerfile) && !apiwrite.Bool(e.values.Get("portsExposes")) {
		if port := application.DetectPort(dockerfile); port != "" {
			e.values.Set("portsExposes", port)
			if err := e.set(e.Record, "ports_exposes", port); err != nil {
				return err
			}
		}
	}
	if e.values.Get("buildPack") == "dockercompose" {
		if err := e.saveServiceDomains(force); err != nil || e.conflicts != nil {
			return err
		}
	}
	if err := e.set(e.Record, "custom_labels", encodedLabels(e.values.Text("customLabels"))); err != nil {
		return err
	}
	return e.save(e.Record)
}

// checkDomains is checkFqdns(): the DNS check of each domain and the dialog for a domain that something else uses.
func (e *applicationEditor) checkDomains(list string, force bool) (bool, error) {
	if !apiwrite.Bool(list) {
		return true, nil
	}
	wanted := strings.Split(strings.TrimSpace(list), ",")
	extra, err := e.extraHosts()
	if err != nil {
		return false, err
	}
	if len(extra) == 0 {
		if err := e.checkRecords(wanted); err != nil {
			return false, err
		}
	}
	if composePack(e.Record) {
		if wanted, err = domains.Of(e.Unit, e.Record); err != nil {
			return false, err
		}
	}
	if clear, err := e.unused(wanted, force); err != nil || !clear {
		return false, err
	}
	return true, e.resetLabels(false)
}

// checkRecords is validateDNSEntry() of each domain. It commits first.
func (e *applicationEditor) checkRecords(wanted []string) error {
	checks, err := models.Exists[models.InstanceSettings](e.Unit.Ctx, "id=0 AND is_dns_validation_enabled")
	if err != nil || !checks {
		return err
	}
	server, err := models.Lock[models.Server](e.Unit.Ctx, e.host.ID)
	if err != nil {
		return err
	}
	for _, domain := range wanted {
		problem, err := dns.New(e.Unit).Mismatch(domain, server)
		if err != nil {
			return err
		}
		if problem != "" {
			e.toast("error", "Validating DNS failed.", problem+"<br><br>Check this <a target='_blank' class='underline dark:text-white' href='https://coolify.io/docs/knowledge-base/dns-configuration'>documentation</a> for further help.")
		}
	}
	return nil
}

// unused fills the dialog when something else uses one of the domains.
func (e *applicationEditor) unused(wanted []string, force bool) (bool, error) {
	if force {
		return true, nil
	}
	found, err := domains.ResourceConflicts(e.Unit, wanted, e.Record, e.TeamID, viewer{e.Context})
	if err != nil || len(found) == 0 {
		return err == nil, err
	}
	e.conflicts = found
	return false, nil
}

// viewer describes the user for the conflicts of domains.
type viewer struct{ *webauth.Context }

func (v viewer) Sees(place domains.Place) (bool, error) {
	access, err := v.AccessTo(place.Team)
	return err == nil && access.Allows("read", place.Project, place.Environment, place.Resource), err
}

func (v viewer) Link(kind string, place domains.Place) string {
	return v.RouteURL("project."+kind+".configuration", "project_uuid", place.Project, "environment_uuid", place.Environment, kind+"_uuid", place.Resource)
}

func (e *applicationEditor) instantSave(confirmed bool) error {
	settings, err := e.Settings()
	if err != nil {
		return err
	}
	if !confirmed && e.flag("isContainerLabelReadonlyEnabled") && !settings.IsContainerLabelReadonlyEnabled {
		if e.lost = e.lostHosts(settings); len(e.lost) > 0 {
			e.values.Set("isContainerLabelReadonlyEnabled", false)
			return nil
		}
	}
	// The credential fields appear only now. Without credentials the proxy gets no authentication labels, so a saved setting
	// would show a public application as protected.
	if e.flag("isHttpBasicAuthEnabled") && !apiwrite.Bool(e.Record.Get("is_http_basic_auth_enabled")) &&
		(strings.TrimSpace(e.values.Text("httpBasicAuthUsername")) == "" || strings.TrimSpace(e.values.Text("httpBasicAuthPassword")) == "") {
		e.toast("info", "Info", "Enter a username and a password, then save to turn on HTTP basic authentication.")
		return nil
	}
	ports, escaped := e.Record.Get("ports_exposes"), settings.IsContainerLabelEscapeEnabled
	preserved, spa, protected := settings.IsPreserveRepositoryEnabled, settings.IsSpa, e.Record.Get("is_http_basic_auth_enabled")
	if err := e.fill(); err != nil {
		return e.refused(err, false)
	}
	if spa != e.values.Get("isSpa") {
		if err := e.generateNginx(e.flag("isSpa")); err != nil {
			return err
		}
	}
	if protected != e.values.Get("isHttpBasicAuthEnabled") || slices.ContainsFunc(e.Record.Dirty(), func(column string) bool {
		return column == "http_basic_auth_hash_algorithm" || slices.ContainsFunc(formNumbers, func(field [2]string) bool { return field[1] == column })
	}) {
		if err := e.save(e.Record); err != nil {
			return err
		}
	}
	e.toast("success", "Success", "Settings saved.")
	if err := e.refresh(); err != nil {
		return err
	}
	if err := e.read(); err != nil {
		return err
	}
	if ports != e.values.Get("portsExposes") || escaped != e.values.Get("isContainerLabelEscapeEnabled") {
		if err := e.resetLabels(false); err != nil {
			return err
		}
	}
	if preserved != e.values.Get("isPreserveRepositoryEnabled") && !e.flag("isPreserveRepositoryEnabled") {
		files, err := models.List[models.LocalFileVolume](e.Unit.Ctx, "id", "resource_type=$1 AND resource_id=$2", e.Record.Model.Class, e.Record.ID())
		if err != nil {
			return err
		}
		for _, file := range files {
			if err := e.Page.saved(func() error { return models.Update(e.Unit.Ctx, file, apiwrite.M("is_based_on_git", false)) }); err != nil {
				return err
			}
		}
	}
	return e.resetLabels(false)
}

// lostHosts are the hosts that only the labels of the user route.
func (e *applicationEditor) lostHosts(settings *models.ApplicationSetting) []string {
	lost := []string{}
	if labels := e.Record.Text("custom_labels"); !composePack(e.Record) && !settings.IsContainerLabelReadonlyEnabled && phpvalue.Filled(labels) {
		host := func(url string) string {
			parsed, _ := phpvalue.ParseURL(url)
			return strings.ToLower(parsed.Host)
		}
		var known []string
		for domain := range strings.SplitSeq(e.Record.Text("fqdn"), ",") {
			known = append(known, host(phpvalue.Trim(domain)))
		}
		for _, url := range dns.LabelURLs(labels) {
			if !slices.Contains(known, host(url)) {
				lost = append(lost, url)
			}
		}
	}
	return lost
}

func (e *applicationEditor) changeBuildPack() error {
	if err := e.fill(); err != nil {
		return e.refused(err, true)
	}
	if pack := e.values.Get("buildPack"); pack == "nixpacks" || pack == "railpack" {
		if err := e.resetLabels(false); err != nil {
			return err
		}
	} else {
		e.values.Set("isStatic", false)
		if err := e.SaveSettings("is_static", false); err != nil {
			return err
		}
	}
	if e.values.Get("buildPack") == "dockercompose" && apiwrite.Blank(e.values.Get("dockerComposeLocation")) {
		e.values.Set("dockerComposeLocation", "/docker-compose.yaml")
		if err := e.set(e.Record, "docker_compose_location", "/docker-compose.yaml"); err != nil {
			return err
		}
	}
	if e.values.Get("buildPack") == "static" {
		e.values.Set("portsExposes", "80")
		if err := e.set(e.Record, "ports_exposes", "80"); err != nil {
			return err
		}
		if err := e.resetLabels(false); err != nil {
			return err
		}
		if err := e.generateNginx(false); err != nil {
			return err
		}
	}
	return e.submit(false)
}

// generateNginx is generateNginxConfiguration().
func (e *applicationEditor) generateNginx(spa bool) error {
	e.values.Set("customNginxConfiguration", application.NginxConfiguration(spa))
	if err := e.fill(); err != nil {
		text, ok := message(err)
		if !ok {
			return err
		}
		e.toast("error", "Error", text)
		return nil
	}
	if err := e.save(e.Record); err != nil {
		return err
	}
	if err := e.refresh(); err != nil {
		return err
	}
	if err := e.read(); err != nil {
		return err
	}
	e.toast("success", "Success", "Nginx configuration generated.")
	return nil
}

// ApplyRecommendation is ApplyApplicationRecommendation.
func ApplyRecommendation(p *Page) (*webauth.Response, error) {
	name, err := p.recommendation()
	if err != nil {
		return nil, err
	}
	settings, err := p.Settings()
	if err != nil {
		return nil, err
	}
	labels := name == useProxyRetry
	switch name {
	case useBuildSecrets:
		if err := p.SaveSettings("use_build_secrets", true); err != nil {
			return nil, err
		}
	case useRailpack:
		if err := p.set(p.Record, "build_pack", "railpack"); err != nil {
			return nil, err
		}
		labels = settings.IsContainerLabelReadonlyEnabled
	}
	if labels {
		if err := p.generateLabels(); err != nil {
			return nil, err
		}
	} else if err := p.save(p.Record); err != nil {
		return nil, err
	}
	return Success(p.Context, "Settings saved. Redeploy the application to apply them.")
}

// InternalHostname is the name of the running container, or else of the first one. An error gives no name.
func InternalHostname(p *Page) (*webauth.Response, error) {
	host, err := p.destinationHost()
	if err != nil {
		return nil, err
	}
	name := any(nil)
	if host != nil {
		env, err := p.env()
		if err != nil {
			return nil, err
		}
		server, err := stopping.LoadServer(p.Unit.Ctx, p.App.DB, host.ID, false)
		if err != nil {
			return nil, err
		}
		if containers, err := (stopping.Deps{Env: env}).ApplicationContainers(p.Unit.Ctx, server, p.Record.UUID(), 0, false); err == nil && len(containers) > 0 {
			current := max(0, slices.IndexFunc(containers, func(c stopping.Container) bool { return c.State == "running" }))
			name = containers[current].Names
		}
	}
	return p.JSON(http.StatusOK, inertia.P("hostname", name))
}
