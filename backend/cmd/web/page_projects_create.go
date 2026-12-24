package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/apiwritedatabases"
	"app/internal/apiwriteservices"
	"app/internal/cloneresource"
	composephp "app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webresource"
)

func init() {
	pages = append(pages, func(app *webauth.App) {
		app.Handle("project.resource.create", createPage)
		app.Handle("project.resource.create.store", createPending)
		app.Handle("project.resource.create.choose", chooseResource)
	})
}

const (
	chosenCreation = "resource_creation_chosen"
	oneClick       = "one-click-service-"
)

// createFlows are the application forms of the page.
var createFlows = []string{"public", "private-gh-app", "private-gitlab-app", "private-gitea-app", "private-deploy-key", "dockerfile", "docker-compose-empty", "docker-image", "static-archive"}

var imageSteps = map[string]string{"postgresql": "select-postgresql-type", "redis": "select-redis-type"}

// creating is the environment of the page, which the user can create resources in.
func creating(c *webauth.Context) (*place, error) {
	p, err := findPlace(c, false)
	if err == nil && !p.allows("write") {
		err = webauth.Forbidden
	}
	return p, err
}

// findPlacement is find_resource_destination_for_current_team(). It is nil without a destination of the current team.
func findPlacement(call *apiwrite.Call, uuid string) (*cloneresource.Destination, error) {
	destination, err := cloneresource.FindDestination(call, uuid)
	if destination == nil || err != nil {
		return nil, err
	}
	return destination, call.Authorize("placeResource", &apiwrite.Resource{Record: destination.Server})
}

// pending is what the page creates after one confirmation: a database, or a service from a template.
type pending struct {
	kind     string
	template *composestore.Template // nil for a database
}

// pendingOf is CreatePendingResource::pendingType(). needsImage tells that the user has to select an image first.
func pendingOf(u *apiwrite.Unit, kind, image string) (p *pending, needsImage bool, err error) {
	if apiwritedatabases.IsEngine(kind) {
		if imageSteps[kind] != "" && !apiwrite.Bool(image) {
			return nil, true, nil
		}
		return &pending{kind: kind}, false, nil
	}
	name, found := strings.CutPrefix(kind, oneClick)
	if !found {
		return nil, false, nil
	}
	template, err := composestore.FindTemplate(u, name)
	if err != nil || template == nil || apiwrite.Blank(template.Compose) {
		return nil, false, err
	}
	return &pending{kind, template}, false, nil
}

// create makes the resource and returns the address of its page.
func (n *pending) create(c *webauth.Context, u *apiwrite.Unit, p *place, at *cloneresource.Destination, image string) (string, error) {
	if n.template == nil {
		if imageSteps[n.kind] == "" {
			image = ""
		}
		database, err := apiwritedatabases.CreateWithImage(u, n.kind, p.environment.id, at.Record, image)
		if err != nil {
			return "", err
		}
		return c.RouteURL("project.database.configuration", append(p.params(), "database_uuid", database.UUID())...), nil
	}
	return createService(c, u, p, apiwriteservices.NewService{Environment: p.environment.id, Server: at.Server.ID(), Destination: at.Record, Compose: n.template.Compose, Template: n.template})
}

func createService(c *webauth.Context, u *apiwrite.Unit, p *place, service apiwriteservices.NewService) (string, error) {
	create := apiwriteservices.CreateFromCompose
	if service.Template == nil {
		create = apiwriteservices.CreateFromForm
	}
	record, err := create(u, service)
	if err != nil {
		return "", err
	}
	if _, err := dns.New(u).Resource(record, p.team, p.access.Allows("write", "", "", "")).QueueAutomatic(nil); err != nil {
		return "", err
	}
	if service.Template == nil {
		if err := apiwriteservices.ApplyPrerequisites(u, record); err != nil {
			return "", err
		}
	}
	return c.RouteURL("project.service.configuration", append(p.params(), "service_uuid", record.UUID())...), nil
}

// loadInFull is InertiaPrefetch::loadInFull().
func loadInFull(c *webauth.Context) *webauth.Response {
	location := c.FullURL()
	if c.PreferredUI() != "svelte" {
		location, _, _ = strings.Cut(location, "?")
		parts := []string{}
		for pair := range strings.SplitSeq(c.R.URL.RawQuery, "&") {
			name, value, _ := strings.Cut(pair, "=")
			if name, _ = url.QueryUnescape(name); name != "" && name != "ui" {
				value, _ = url.QueryUnescape(value)
				parts = append(parts, url.PathEscape(name)+"="+url.PathEscape(value))
			}
		}
		location += "?" + strings.Join(append(parts, "ui=svelte"), "&")
	}
	return c.Location(location)
}

// wasChosen tells that the user selected this resource in the search already, so the page creates it at once.
func wasChosen(c *webauth.Context, key [][2]string) bool {
	chosen := c.Session.Pull(chosenCreation).Items()
	if len(chosen) != len(key) {
		return false
	}
	for i, item := range chosen {
		if value, ok := item.Value.Str(); !ok || item.Key.String() != key[i][0] || value != key[i][1] {
			return false
		}
	}
	return true
}

func createPage(c *webauth.Context) (*webauth.Response, error) {
	kind, uuid, image := c.Query("type"), c.Query("destination"), c.Query("database_image")
	if c.R.Header.Get("Purpose") == "prefetch" && c.Session.Has(chosenCreation) {
		return loadInFull(c), nil
	}
	chosen := wasChosen(c, [][2]string{{"project_uuid", c.Params["project_uuid"]}, {"environment_uuid", c.Params["environment_uuid"]}, {"type", kind},
		{"destination", uuid}, {"database_image", image}})
	if image != "" {
		in := apiwrite.Input{Map: apiwrite.M("database_image", image)}
		if in.Validate(nil, apiwrite.F("database_image", apiwrite.RuleFunc(apiwrite.DockerImageFormat))).Any() {
			return nil, &webauth.Abort{Status: http.StatusUnprocessableEntity, Message: "The database image format is invalid."}
		}
	}
	p, err := findPlace(c, false)
	if isMissing(err) {
		return c.Redirect(c.RouteURL("dashboard")), nil
	}
	if err != nil {
		return nil, err
	}
	if !p.allows("write") {
		return nil, webauth.Forbidden
	}
	props, err := createProps(c, p)
	if err != nil {
		return nil, err
	}
	missing := false
	err = c.Write(func(u *apiwrite.Unit) error {
		if uuid != "" {
			at, err := findPlacement(callIn(c, u), uuid)
			if err != nil {
				return err
			}
			if at == nil {
				missing = true
				return nil
			}
			wanted, needsImage, err := pendingOf(u, kind, image)
			if err != nil {
				return err
			}
			switch {
			case needsImage:
			case wanted != nil:
				shown, err := wanted.props(c, u, uuid, image, chosen)
				if err != nil {
					return err
				}
				props = props.With("mode", "pending").With("pending", shown)
				return nil
			case slices.Contains(createFlows, kind):
				flow, err := flowProps(c, u, kind)
				if err != nil {
					return err
				}
				props = props.With("mode", kind).With("destination", uuid).With("flow", flow)
				return nil
			}
		}
		selection, err := selectProps(c, u)
		if err != nil {
			return err
		}
		props = props.With("select", selection).With("catalog", inertia.Defer(func() (any, error) { return resourceCatalog(c) }))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if missing {
		return c.Redirect(c.RouteURL("dashboard")), nil
	}
	return c.Render("Project/Resource/Create", props)
}

func isMissing(err error) bool {
	abort, ok := err.(*webauth.Abort)
	return ok && abort.Status == http.StatusNotFound
}

func (n *pending) props(c *webauth.Context, u *apiwrite.Unit, destination, image string, chosen bool) (inertia.Props, error) {
	var shownImage, logo any
	if image != "" {
		shownImage = image
	}
	name := n.kind
	if n.template != nil {
		name = n.template.Key
		catalog, err := composestore.Catalog(u)
		if err != nil {
			return nil, err
		}
		for _, entry := range catalog {
			if entry.Key == name {
				logo = templateLogos(c, entry.Data.Get("logo")).Get("logo")
			}
		}
	}
	return inertia.P("type", n.kind, "destination", destination, "databaseImage", shownImage, "createOnLoad", chosen, "pendingName", apiwrite.Headline(name), "pendingLogo", logo), nil
}

func createProps(c *webauth.Context, p *place) (inertia.Props, error) {
	breadcrumbs, err := placeBreadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	urls := inertia.Props{}
	for _, route := range [][2]string{{"page", ""}, {"store", ".store"}, {"choose", ".choose"}, {"checkPublic", ".public"}, {"scan", ".scan"}, {"configPlan", ".config-plan"},
		{"configCreate", ".config-create"}, {"repositories", ".repositories"}, {"branches", ".branches"}, {"storeApplication", ".application"}} {
		urls = urls.With(route[0], c.Path("project.resource.create"+route[1], p.params()...))
	}
	urls = urls.With("staticArchiveUpload", c.Path("upload.static-archive")).
		With("staticArchivePrepareS3", c.Path("project.resource.create.static-archive.prepare-s3", p.params()...)).
		With("canvas", c.Path("deploy-canvas")+"?project="+p.project.uuid+"&environment="+p.environment.uuid).With("servers", c.Path("server.index"))
	examples := []inertia.Props{}
	for _, example := range [][2]string{{"https://github.com/coollabsio/coolify-examples", "main"}, {"https://github.com/coollabsio/coolify-examples/tree/nodejs-fastify", "nodejs-fastify"},
		{"https://gitea.com/sedlav/expressjs.git", "main"}, {"https://gitlab.com/andrasbacsai/nodejs-example.git", "main"}} {
		examples = append(examples, inertia.P("url", example[0], "branch", example[1]))
	}
	return inertia.P("title", limit(p.project.name, 10)+" > New | Coolify", "breadcrumbs", breadcrumbs, "urls", urls,
		"texts", inertia.P("repositoryUrlHelper", inertia.P("labels", inertia.P("examples", "Examples", "public", "Public repository", "private", "Private repository",
			"branch", "The URL selects the branch:"), "examples", examples), "nixpacksDeprecated", webresource.NixpacksDeprecated), "mode", "select"), nil
}

type usableServer struct {
	record, settings *apiwrite.Record
}

func (s usableServer) swarm() bool {
	return apiwrite.Bool(s.settings.Raw("is_swarm_manager")) || apiwrite.Bool(s.settings.Raw("is_swarm_worker"))
}

// usableServers are Server::isUsable() where the user can place resources, and Server::isUsableBuildServer(), by name.
func usableServers(c *webauth.Context, u *apiwrite.Unit) (servers, builders []usableServer, err error) {
	records, err := u.List("server", "id", "team_id=$1", c.Team.ID)
	if err != nil {
		return nil, nil, err
	}
	for _, record := range records {
		settings, err := u.ServerSettings(record.ID())
		if err != nil {
			return nil, nil, err
		}
		if settings == nil || !apiwrite.Bool(settings.Raw("is_reachable")) || !apiwrite.Bool(settings.Raw("is_usable")) ||
			apiwrite.Bool(settings.Raw("is_swarm_worker")) || apiwrite.Bool(settings.Raw("force_disabled")) {
			continue
		}
		server := usableServer{record, settings}
		if apiwrite.ServerRole(settings) == "build" {
			builders = append(builders, server)
			continue
		}
		if err := callIn(c, u).Authorize("placeResource", &apiwrite.Resource{Record: record}); apiwrite.IsDenied(err) {
			continue
		} else if err != nil {
			return nil, nil, err
		}
		servers = append(servers, server)
	}
	for _, list := range [][]usableServer{servers, builders} {
		slices.SortStableFunc(list, func(a, b usableServer) int { return phpvalue.Compare(a.record.Text("name"), b.record.Text("name")) })
	}
	return servers, builders, nil
}

func networksOf(u *apiwrite.Unit, server *apiwrite.Record) (standalone, swarm []*apiwrite.Record, err error) {
	if standalone, err = u.List("standalone_docker", "id", "server_id=$1", server.ID()); err == nil {
		swarm, err = u.List("swarm_docker", "id", "server_id=$1", server.ID())
	}
	return standalone, swarm, err
}

func selectProps(c *webauth.Context, u *apiwrite.Unit) (inertia.Props, error) {
	servers, builders, err := usableServers(c, u)
	if err != nil {
		return nil, err
	}
	offered, builds := []inertia.Props{}, []inertia.Props{}
	var step any
	for _, s := range servers {
		standalone, swarm, err := networksOf(u, s.record)
		if err != nil {
			return nil, err
		}
		dockers, swarms := []inertia.Props{}, []inertia.Props{}
		for _, network := range standalone {
			dockers = append(dockers, inertia.P("uuid", network.UUID(), "name", network.Get("name"), "network", network.Get("network")))
		}
		for _, network := range swarm {
			swarms = append(swarms, inertia.P("uuid", network.UUID(), "name", network.Get("name")))
		}
		description := s.record.Get("description")
		if !apiwrite.Bool(description) {
			description = s.record.Get("ip")
		}
		offered = append(offered, inertia.P("id", s.record.ID(), "name", s.record.Get("name"), "description", description, "isSwarm", s.swarm(), "onlyStandalone", !s.swarm(),
			"standaloneDockers", dockers, "swarmDockers", swarms))
		// A link from the global search opens on the step of the image.
		if image := imageSteps[c.Query("type")]; image != "" && c.Query("server_id") == strconv.FormatInt(s.record.ID(), 10) &&
			slices.ContainsFunc(append(standalone, swarm...), func(network *apiwrite.Record) bool { return network.UUID() == c.Query("destination") }) {
			step = inertia.P("step", image, "type", c.Query("type"), "serverId", s.record.ID(), "destination", c.Query("destination"))
		}
	}
	for _, s := range builders {
		builds = append(builds, inertia.P("id", s.record.ID(), "name", s.record.Get("name"), "settingsUrl", c.Path("server.show", "server_uuid", s.record.UUID())))
	}
	return inertia.P("servers", offered, "buildServers", builds, "onlyBuildServerAvailable", len(servers) == 0 && len(builders) > 0, "initialStep", step), nil
}

var databaseImageRules = apiwrite.F("database_image", "nullable", "string", "max:255", apiwrite.RuleFunc(apiwrite.DockerImageFormat))

func createPending(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("type", "required|string|max:255"), apiwrite.F("destination", "required|string|max:255"), databaseImageRules); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	p, err := creating(c)
	if err != nil {
		return nil, err
	}
	location := ""
	err = c.Write(func(u *apiwrite.Unit) error {
		at, err := findPlacement(callIn(c, u), in.Text("destination"))
		if err != nil {
			return err
		}
		if at == nil {
			return webauth.NotFound
		}
		wanted, _, err := pendingOf(u, in.Text("type"), in.Text("database_image"))
		if err != nil {
			return err
		}
		if wanted == nil {
			return &webauth.Abort{Status: http.StatusUnprocessableEntity}
		}
		location, err = wanted.create(c, u, p, at, in.Text("database_image"))
		return err
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", location))
}

// chooseResource is the end of the picker: it creates a database or a service, and opens the form of an application.
func chooseResource(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("type", "required|string|max:255"), apiwrite.F("server_id", "required|integer|min:0"),
		apiwrite.F("destination", "required|string|max:255"), databaseImageRules); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	p, err := creating(c)
	if err != nil {
		return nil, err
	}
	kind := in.Text("type")
	if !strings.HasPrefix(kind, oneClick) {
		kind = composephp.Slug(apiwrite.Lower(kind))
	}
	location := ""
	err = c.Write(func(u *apiwrite.Unit) error {
		servers, _, err := usableServers(c, u)
		if err != nil {
			return err
		}
		standaloneOnly := apiwritedatabases.IsEngine(kind) || strings.HasPrefix(kind, "one-click-service") || strings.HasPrefix(kind, "docker-compose-empty")
		selected := slices.IndexFunc(servers, func(s usableServer) bool {
			return s.record.ID() == apiwrite.Int(in.Get("server_id")) && (!standaloneOnly || !s.swarm())
		})
		if selected < 0 {
			return webauth.NotFound
		}
		networks, err := serverNetworks(u, servers[selected].record)
		if err != nil {
			return err
		}
		network := slices.IndexFunc(networks, func(n *apiwrite.Record) bool { return n.UUID() == in.Text("destination") })
		if network < 0 {
			return webauth.NotFound
		}
		at := &cloneresource.Destination{Record: networks[network], Server: servers[selected].record}
		image := ""
		if imageSteps[kind] != "" {
			if image = in.Text("database_image"); image == "" {
				return &webauth.Abort{Status: http.StatusUnprocessableEntity}
			}
		}
		wanted, _, err := pendingOf(u, kind, image)
		if err != nil {
			return err
		}
		if wanted != nil {
			location, err = wanted.create(c, u, p, at, image)
			return err
		}
		if strings.HasPrefix(kind, oneClick) {
			return webauth.NotFound
		}
		location = c.Path("project.resource.create", p.params()...) + "?type=" + url.PathEscape(kind) + "&destination=" + url.PathEscape(at.UUID()) +
			"&server_id=" + strconv.FormatInt(at.Server.ID(), 10)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", location))
}

const (
	devRepository = "https://github.com/coollabsio/coolify-examples/tree/main"
	devDockerfile = "FROM nginx\nEXPOSE 80\nCMD [\"nginx\", \"-g\", \"daemon off;\"]\n"
)

// flowProps are the values that an application form starts with.
func flowProps(c *webauth.Context, u *apiwrite.Unit, kind string) (any, error) {
	dev := func(value string) string {
		if c.App.Env == "local" {
			return value
		}
		return ""
	}
	switch kind {
	case "public":
		return inertia.P("repositoryUrl", dev(devRepository)), nil
	case "private-gh-app", "private-gitlab-app", "private-gitea-app":
		return gitAppProps(c, u, strings.TrimSuffix(strings.TrimPrefix(kind, "private-"), "-app"))
	case "private-deploy-key":
		keys, err := deployKeyOptions(c, u)
		return inertia.P("repositoryUrl", dev(devRepository), "privateKeys", keys, "privateKeysUrl", c.Path("security.private-key.index")), err
	case "dockerfile":
		return inertia.P("dockerfile", dev(devDockerfile)), nil
	case "static-archive":
		toS3, err := uploadsToS3(u)
		return inertia.P("toS3", toS3), err
	case "docker-compose-empty":
		example, _ := os.ReadFile(filepath.Join(webauth.Setting("COOLIFY_ROOT", ".."), "templates", "test-database-detection.yaml"))
		return inertia.P("dockerComposeRaw", dev(string(example))), nil
	}
	return []any{}, nil
}
