package serverops

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"app/handlers/web/servers"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/registrylogins"
	"app/internal/webauth"
	"app/models"
)

// registryProvider is a row of LoginDockerRegistry::PROVIDERS. A provider with a host rule has one host per region or
// account, so the user enters it.
type registryProvider struct {
	key, label, registry, username, placeholder, hint string
	host                                              *regexp.Regexp
	rule                                              string
}

func hosted(key, label, username, placeholder, hint, rule string) registryProvider {
	return registryProvider{key, label, "", username, placeholder, hint, regexp.MustCompile(rule), "regex:/" + rule + "/"}
}

var registryProviders = []registryProvider{
	{key: "dockerhub", label: "Docker Hub", registry: "docker.io", placeholder: "docker.io", hint: "Use your Docker Hub username and a personal access token."},
	{key: "ghcr", label: "GitHub Container Registry", registry: "ghcr.io", placeholder: "ghcr.io",
		hint: "Use your GitHub username and a personal access token (classic) with the read:packages scope."},
	{key: "gitlab", label: "GitLab Container Registry", registry: "registry.gitlab.com", placeholder: "registry.gitlab.com",
		hint: "Use a deploy token or a personal access token with the read_registry scope."},
	hosted("google", "Google Artifact Registry", "_json_key", "europe-west1-docker.pkg.dev",
		"Paste the JSON key of a service account with the Artifact Registry Reader role.", `(^|\.)gcr\.io$|-docker\.pkg\.dev$`),
	hosted("azure", "Azure Container Registry", "", "myregistry.azurecr.io", "Use a service principal ID and secret, or a repository-scoped token.", `\.azurecr\.(io|cn|us)$`),
	hosted("aws", "AWS ECR", "AWS", "123456789012.dkr.ecr.eu-west-1.amazonaws.com",
		"Paste the output of aws ecr get-login-password. This token expires after 12 hours.", `^[0-9]{12}\.dkr\.ecr(-fips)?\.[a-z0-9-]+\.amazonaws\.com(\.cn)?$`),
	{key: "custom", label: "Other", placeholder: "registry.example.com"},
}

// providerOf is providerFor(): the provider of a registry host.
func providerOf(registry string) registryProvider {
	for _, provider := range registryProviders {
		if provider.registry == registry || provider.host != nil && provider.host.MatchString(registry) {
			return provider
		}
	}
	return registryProviders[len(registryProviders)-1]
}

func providerProps() []inertia.Props {
	rows := []inertia.Props{}
	for _, p := range registryProviders {
		rows = append(rows, inertia.P("value", p.key, "label", p.label, "registry", p.registry, "username", p.username, "placeholder", p.placeholder, "hint", p.hint))
	}
	return rows
}

func registryCard(c *webauth.Context, s *servers.Server) inertia.Props {
	path := func(action string) string { return c.Path("registries.server."+action, "uuid", s.UUID) }
	return inertia.P("uuid", s.UUID, "name", s.Name, "functional", s.Functional(), "href", serverPath(c, s, "server.show"),
		"urls", inertia.P("rows", path("rows"), "test", path("test"), "logout", path("logout"), "login", path("login")))
}

// RegistriesPage lists the servers of the current team. Only its admins open it.
func RegistriesPage(c *webauth.Context) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	list, err := servers.Own(c)
	if err != nil {
		return nil, err
	}
	cards, options := []inertia.Props{}, []inertia.Props{}
	for _, s := range list {
		cards = append(cards, registryCard(c, s))
		if s.Functional() {
			options = append(options, inertia.P("value", s.UUID, "label", s.Name))
		}
	}
	return c.Render("Server/DockerRegistries", inertia.P("title", "Docker Registries | Coolify", "servers", cards, "serverOptions", options,
		"providers", providerProps(), "loginUrl", c.Path("registries.login")))
}

func ServerRegistries(c *webauth.Context) (*webauth.Response, error) {
	s, missing, err := pageServer(c)
	if s == nil {
		return missing, err
	}
	if err := s.Authorize(c); err != nil {
		return nil, err
	}
	return servers.Render(c, s, "server.registries", "Server/Registries",
		inertia.P("title", titled(s, "Registries"), "server", registryCard(c, s), "providers", providerProps()))
}

// registryServer finds the server of a card in every team of the user.
func registryServer(c *webauth.Context) (*servers.Server, error) {
	s, err := servers.FindOwn(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	return s, s.Authorize(c)
}

// RegistryRows reads the logins of a server.
func RegistryRows(c *webauth.Context) (*webauth.Response, error) {
	s, err := registryServer(c)
	if err != nil {
		return nil, err
	}
	var users []registrylogins.User
	if err := s.Change(c, func(u *apiwrite.Unit, _ *models.Server, _ *models.ServerSetting) (err error) {
		// An admin of the team of the server sees every resource on it.
		users, err = registrylogins.Users(u, &registrylogins.By{URL: c.URL}, s.Server)
		return err
	}); err != nil {
		return nil, err
	}
	loaded, problem := registrylogins.Load(c, c.App.Write.Remote, s.Server, s.Functional(), users)
	rows := []any{}
	for _, row := range loaded {
		fields := row.Map()
		fields.Set("provider", providerOf(row.Registry).key)
		rows = append(rows, fields)
	}
	return c.JSON(http.StatusOK, inertia.P("registries", rows, "error", problem))
}

// registryField reads the registry of a card. It is the text that the user sent.
func registryField(c *webauth.Context) (*servers.Server, string, error) {
	s, err := registryServer(c)
	if err != nil {
		return nil, "", err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("registry", "required", "string", "max:255")); errs.Any() {
		return nil, "", webauth.Errors(errs)
	}
	return s, registrylogins.Normalize(in.Text("registry")), nil
}

func toastTitled(kind, title, html string) inertia.Props {
	return inertia.P("type", kind, "title", title, "description", html)
}

// RegistryTest logs in with the saved credentials of a registry.
func RegistryTest(c *webauth.Context) (*webauth.Response, error) {
	s, registry, err := registryField(c)
	if err != nil {
		return nil, err
	}
	known := false
	if s.Functional() {
		// PHP treats a configuration that it cannot read as one without logins.
		logins, _ := registrylogins.Saved(c, c.App.Write.Remote, s.Server)
		_, known = logins[registry]
	}
	if !known {
		return c.JSON(http.StatusOK, inertia.P("registry", registry, "check", nil))
	}
	message, shown := "The login works.", toastTitled("success", "Success", escape("The login for "+registry+" works."))
	err = registrylogins.Check(c, c.App.Write.Remote, s.Server, registry)
	if err != nil {
		message, shown = err.Error(), toastTitled("error", "The login for "+registry+" does not work.", escape(err.Error()))
	}
	return c.JSON(http.StatusOK, inertia.P("registry", registry, "check", inertia.P("ok", err == nil, "message", message), "toast", shown))
}

func RegistryLogout(c *webauth.Context) (*webauth.Response, error) {
	s, registry, err := registryField(c)
	if err != nil {
		return nil, err
	}
	refused := ""
	if !registrylogins.Valid(registry) {
		refused = "The registry name is not valid."
	} else if err := registrylogins.LogOut(c, c.App.Write.Remote, s.Server, registry); err != nil {
		refused = escape(err.Error())
	}
	if refused != "" {
		return c.JSON(http.StatusOK, inertia.P("toast", toastTitled("error", "Logout failed.", refused)))
	}
	if err := s.Change(c, func(u *apiwrite.Unit, _ *models.Server, _ *models.ServerSetting) error {
		return registrylogins.Audit(u, "ui", s.Server, "logout", registry, nil)
	}); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toast", toastTitled("success", "Success", escape("Deleted the login for "+registry+"."))))
}

// RegistryLogin logs in on the server of a card.
func RegistryLogin(c *webauth.Context) (*webauth.Response, error) {
	s, err := registryServer(c)
	if err != nil {
		return nil, err
	}
	edited, _ := c.Form().Get("editRegistry").(string)
	if apiwrite.Blank(edited) {
		return logInto(c, []*servers.Server{s}, "", false)
	}
	return logInto(c, []*servers.Server{s}, registrylogins.Normalize(edited), true)
}

// RegistriesLogin logs in on the servers that the user selected.
func RegistriesLogin(c *webauth.Context) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	in := c.Form()
	if errs := in.Validate(apiwrite.Messages{"selectedServers.required": "Choose at least one server."},
		apiwrite.F("selectedServers", "required", "array", "min:1"), apiwrite.F("selectedServers.*", "string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	selected := []string{}
	add := func(value any) {
		if uuid := apiwrite.String(value); !slices.Contains(selected, uuid) {
			selected = append(selected, uuid)
		}
	}
	switch list := in.Get("selectedServers").(type) {
	case []any:
		for _, value := range list {
			add(value)
		}
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			add(list.Get(key))
		}
	}
	own, err := servers.Own(c)
	if err != nil {
		return nil, err
	}
	own = slices.DeleteFunc(own, func(s *servers.Server) bool { return !slices.Contains(selected, s.UUID) })
	if len(own) != len(selected) {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	return logInto(c, own, "", false)
}

// logInto is login() with LoginDockerRegistry. isEdit replaces the login of the registry edited.
func logInto(c *webauth.Context, targets []*servers.Server, edited string, isEdit bool) (*webauth.Response, error) {
	in := c.Form()
	provider, registry := providerOf(edited), edited
	if !isEdit {
		chosen := in.Get("provider")
		switch chosen.(type) {
		case []any, *apiwrite.Map:
			return nil, errors.New("the provider of a registry login is a list")
		}
		provider = registryProviders[len(registryProviders)-1]
		if i := slices.IndexFunc(registryProviders, func(p registryProvider) bool { return p.key == apiwrite.String(chosen) }); i >= 0 {
			provider = registryProviders[i]
		}
		if registry = provider.registry; registry == "" {
			typed, _ := in.Get("registry").(string)
			registry = registrylogins.Normalize(typed)
		}
	}
	hint, rules := registrylogins.Hint, []any{"required", "string", "max:255", "regex:/" + registrylogins.Pattern + "/"}
	if !isEdit && provider.rule != "" {
		hint = "Enter a valid " + provider.label + " host, for example " + provider.placeholder + ". Choose Other for a different registry."
		rules = append(rules, provider.rule)
	}
	form := apiwrite.Input{Map: apiwrite.M("registry", registry, "username", in.Get("username"), "password", in.Get("password"))}
	if errs := form.Validate(apiwrite.Messages{"registry.regex": hint, "username.regex": "The username must not contain spaces."},
		apiwrite.F("registry", rules...), apiwrite.F("username", "required", "string", "max:255", `regex:/^[^\s]+$/`),
		apiwrite.F("password", "required", "string", "max:20000")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	action, done := "login", "Logged in to "+registry+"."
	if isEdit {
		action, done = "login_updated", "Updated the login for "+registry+"."
	}
	changed, failures := []string{}, apiwrite.M()
	for _, s := range targets {
		failed := registrylogins.LogIn(c, c.App.Write.Remote, s.Server, registry, form.Text("username"), form.Text("password"))
		if err := s.Change(c, func(u *apiwrite.Unit, _ *models.Server, _ *models.ServerSetting) error {
			return registrylogins.Audit(u, "ui", s.Server, action, registry, failed)
		}); err != nil {
			return nil, err
		}
		if failed != nil {
			failures.Set(s.Name, failed.Error())
		} else {
			changed = append(changed, s.UUID)
		}
	}
	shown := toastTitled("success", "Success", escape(done))
	if failures.Len() > 0 {
		details := []string{}
		for _, name := range failures.Keys() {
			text := escape(failures.Get(name).(string))
			if len(targets) > 1 {
				text = escape(name) + ": " + text
			}
			details = append(details, text)
		}
		title := "Login failed on some servers."
		if failures.Len() == len(targets) {
			title = "Login failed."
		}
		shown = toastTitled("error", title, strings.Join(details, "<br>"))
	}
	return c.JSON(http.StatusOK, inertia.P("ok", failures.Len() == 0, "registry", registry, "changed", changed, "toast", shown))
}
