// Package create has the page that creates a resource in an environment.
package create

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/cloneresource"
	"app/internal/clusternode"
	composephp "app/internal/compose/php"
	"app/internal/config"
	"app/internal/databases"
	"app/internal/inertia"
	"app/internal/newresource"
	"app/internal/nodeengine"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/webauth"
	"app/models"
)

const (
	chosenCreation = "resource_creation_chosen"
)

// createFlows are the application forms of the page.
var createFlows = []string{"public", "private-gh-app", "private-gitlab-app", "private-gitea-app", "private-deploy-key", "dockerfile", "docker-compose-empty", "docker-image", "static-archive"}

// creating is the environment of the page, which the user can create resources in.
func creating(c *webauth.Context) (*places.Place, error) {
	p, err := places.Find(c, false)
	if err == nil && !p.Allows("write") {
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
	return destination, cloneresource.AuthorizePlacement(call, destination.Server)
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

// creationKey is CreatePendingResource::creationKey().
func creationKey(project, environment string, values map[string]string) [][2]string {
	value := func(name string) string {
		switch name {
		case "project_uuid":
			return project
		case "environment_uuid":
			return environment
		}
		return values[name]
	}
	key := [][2]string{}
	for _, name := range []string{"project_uuid", "environment_uuid", "type", "destination", "database_image", "cluster", "server", "placement"} {
		key = append(key, [2]string{name, value(name)})
	}
	return key
}

// queryCreationKey is creationKey() from the query of the page.
func queryCreationKey(c *webauth.Context, project, environment string) [][2]string {
	values := map[string]string{}
	for _, name := range []string{"type", "destination", "database_image", "cluster", "server", "placement"} {
		values[name] = c.Query(name)
	}
	return creationKey(project, environment, values)
}

// rememberChosen is CreatePendingResource::rememberChosenCreation().
func rememberChosen(c *webauth.Context, key [][2]string) {
	list := phpserialize.List()
	for _, item := range key {
		list.Set(item[0], phpserialize.Text(item[1]))
	}
	c.Session.Put(chosenCreation, list)
}

// wasChosen tells that the user selected this resource in the search already, so the page creates it at once.
func wasChosen(c *webauth.Context, key [][2]string) bool {
	chosen := c.Session.Pull(chosenCreation).Items()
	if len(chosen) != len(key) {
		return false
	}
	values := map[string]string{}
	for _, item := range chosen {
		value, ok := item.Value.Str()
		if !ok {
			return false
		}
		values[item.Key.String()] = value
	}
	for _, item := range key {
		if value, ok := values[item[0]]; !ok || value != item[1] {
			return false
		}
	}
	return true
}

// clusterDatabaseImageStep opens the image step of PostgreSQL for a cluster target.
func clusterDatabaseImageTarget(c *webauth.Context) string {
	if c.Query("type") != "postgresql" {
		return ""
	}
	return queryTarget(c)
}

func Show(c *webauth.Context) (*webauth.Response, error) {
	kind, uuid, image := c.Query("type"), c.Query("destination"), c.Query("database_image")
	if c.R.Header.Get("Purpose") == "prefetch" && c.Session.Has(chosenCreation) {
		return loadInFull(c), nil
	}
	if image != "" {
		in := apiwrite.Input{Map: apiwrite.M("database_image", image)}
		if in.Validate(nil, apiwrite.F("database_image", apiwrite.RuleFunc(apiwrite.DockerImageFormat))).Any() {
			return nil, &webauth.Abort{Status: http.StatusUnprocessableEntity, Message: "The database image format is invalid."}
		}
	}
	p, err := places.Find(c, false)
	if places.IsMissing(err) {
		return c.Redirect(c.RouteURL("dashboard")), nil
	}
	if err != nil {
		return nil, err
	}
	chosen := wasChosen(c, queryCreationKey(c, p.Project.UUID, p.Environment.UUID))
	if !p.Allows("write") {
		return nil, webauth.Forbidden
	}
	props, err := createProps(c, p)
	if err != nil {
		return nil, err
	}
	missing := false
	clusters, err := clusterTargets(c, p)
	if err != nil {
		return nil, err
	}
	selectPage := func(u *apiwrite.Unit) error {
		selection, err := selectProps(c, u, clusters)
		if err != nil {
			return err
		}
		props = props.With("select", selection).With("catalog", inertia.Defer(func() (any, error) { return resourceCatalog(c, clusters) }))
		return nil
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		target := queryTarget(c)
		if kind == dockerImage && target != "" {
			flow, err := imageFlow(c, u, p)
			props = props.With("mode", kind).With("flow", flow)
			return err
		}
		if target != "" {
			enabled, err := clusternode.Enabled(u.Ctx)
			if err != nil {
				return err
			}
			if enabled {
				if slices.Contains(clusterBuilds, kind) {
					flow, err := clusterFlow(c, u, p, kind)
					props = props.With("mode", "cluster-"+kind).With("flow", flow)
					return err
				}
				spread := strings.HasPrefix(target, "cluster:") && c.Query("placement") == "spread"
				if strings.HasPrefix(kind, newresource.OneClick) {
					wanted, _, err := newresource.PendingOf(u, kind, "")
					if err != nil {
						return err
					}
					if wanted == nil {
						return webauth.NotFound
					}
					if _, _, err := findTarget(u.Ctx, p.Team, target); err != nil {
						return err
					}
					shown, err := wanted.Props(c, u, "", "", chosen)
					if err != nil {
						return err
					}
					props = props.With("mode", "pending").With("pending", shown.With("destination", nil).With("target", target).With("spread", spread))
					return nil
				}
				if engine := nodeengine.Find(kind); engine != nil {
					if engine.Type == "postgresql" && strings.TrimSpace(image) == "" {
						return selectPage(u)
					}
					if _, _, err := findTarget(u.Ctx, p.Team, target); err != nil {
						return err
					}
					var shownImage any
					if image != "" {
						shownImage = image
					}
					props = props.With("mode", "pending").With("pending", inertia.P(
						"type", kind, "target", target, "spread", spread, "databaseImage", shownImage, "createOnLoad", chosen,
						"pendingName", apiwrite.Headline(kind), "pendingLogo", nil))
					return nil
				}
			}
		}
		if uuid != "" {
			at, err := findPlacement(newresource.Call(c, u), uuid)
			if err != nil {
				return err
			}
			if at == nil {
				missing = true
				return nil
			}
			wanted, needsImage, err := newresource.PendingOf(u, kind, image)
			if err != nil {
				return err
			}
			switch {
			case needsImage:
			case wanted != nil:
				shown, err := wanted.Props(c, u, uuid, image, chosen)
				if err != nil {
					return err
				}
				props = props.With("mode", "pending").With("pending", shown)
				return nil
			case slices.Contains(createFlows, kind):
				flow, err := flowProps(c, u, p, kind)
				if err != nil {
					return err
				}
				props = props.With("mode", kind).With("destination", uuid).With("flow", flow)
				return nil
			}
		}
		return selectPage(u)
	})
	if err != nil {
		return nil, err
	}
	if missing {
		return c.Redirect(c.RouteURL("dashboard")), nil
	}
	return c.Render("Project/Resource/Create", props)
}

func createProps(c *webauth.Context, p *places.Place) (inertia.Props, error) {
	breadcrumbs, err := places.Breadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	urls := inertia.Props{}
	for _, route := range [][2]string{{"page", ""}, {"store", ".store"}, {"choose", ".choose"}, {"chooseCluster", ".cluster.choose"}, {"storeCluster", ".cluster.store"}, {"checkPublic", ".public"}, {"scan", ".scan"}, {"configPlan", ".config-plan"},
		{"configCreate", ".config-create"}, {"repositories", ".repositories"}, {"branches", ".branches"}, {"storeApplication", ".application"},
		{"clusterRepositories", ".cluster.repositories"}, {"clusterBranches", ".cluster.branches"}, {"storeClusterApplication", ".cluster.application"}} {
		urls = urls.With(route[0], c.Path("project.resource.create"+route[1], p.Params()...))
	}
	urls = urls.With("staticArchiveUpload", c.Path("upload.static-archive")).
		With("staticArchivePrepareS3", c.Path("project.resource.create.static-archive.prepare-s3", p.Params()...)).
		With("canvas", c.Path("deploy-canvas")+"?project="+p.Project.UUID+"&environment="+p.Environment.UUID).With("servers", c.Path("server.index"))
	examples := []inertia.Props{}
	for _, example := range [][2]string{{"https://github.com/coollabsio/coolify-examples", "main"}, {"https://github.com/coollabsio/coolify-examples/tree/nodejs-fastify", "nodejs-fastify"},
		{"https://gitea.com/sedlav/expressjs.git", "main"}, {"https://gitlab.com/andrasbacsai/nodejs-example.git", "main"}} {
		examples = append(examples, inertia.P("url", example[0], "branch", example[1]))
	}
	return inertia.P("title", phpvalue.Shorten(p.Project.Name, 10)+" > New | Coolify", "breadcrumbs", breadcrumbs, "urls", urls,
		"texts", inertia.P("repositoryUrlHelper", inertia.P("labels", inertia.P("examples", "Examples", "public", "Public repository", "private", "Private repository",
			"branch", "The URL selects the branch:"), "examples", examples), "nixpacksDeprecated", resources.NixpacksDeprecated), "mode", "select"), nil
}

func networksOf(u *apiwrite.Unit, server int64) (standalone []*models.StandaloneDocker, swarm []*models.SwarmDocker, err error) {
	if standalone, err = models.List[models.StandaloneDocker](u.Ctx, "id", "server_id=$1", server); err == nil {
		swarm, err = models.List[models.SwarmDocker](u.Ctx, "id", "server_id=$1", server)
	}
	return standalone, swarm, err
}

func selectProps(c *webauth.Context, u *apiwrite.Unit, clusters []*clusterTarget) (inertia.Props, error) {
	servers, builders, err := newresource.UsableServers(c, u)
	if err != nil {
		return nil, err
	}
	offered, builds := []inertia.Props{}, []inertia.Props{}
	var step any
	if target := clusterDatabaseImageTarget(c); target != "" {
		if enabled, err := clusternode.Enabled(u.Ctx); err != nil {
			return nil, err
		} else if enabled {
			step = inertia.P("step", "select-postgresql-type", "type", c.Query("type"), "serverId", nil, "destination", "",
				"clusterTarget", target, "unavailable", nil)
		}
	}
	for _, s := range servers {
		standalone, swarm, err := networksOf(u, s.ID)
		if err != nil {
			return nil, err
		}
		dockers, swarms := []inertia.Props{}, []inertia.Props{}
		for _, network := range standalone {
			dockers = append(dockers, inertia.P("uuid", network.UUID, "name", network.Name, "network", network.Network))
		}
		for _, network := range swarm {
			swarms = append(swarms, inertia.P("uuid", network.UUID, "name", network.Name))
		}
		description := any(s.Description)
		if !apiwrite.Bool(description) {
			description = s.IP
		}
		offered = append(offered, inertia.P("id", s.ID, "name", s.Name, "description", description, "isSwarm", s.Swarm(), "onlyStandalone", !s.Swarm(),
			"standaloneDockers", dockers, "swarmDockers", swarms))
		// A link from the global search opens on the step of the image.
		if image := newresource.ImageSteps[c.Query("type")]; step == nil && image != "" && c.Query("server_id") == strconv.FormatInt(s.ID, 10) &&
			(slices.ContainsFunc(standalone, func(network *models.StandaloneDocker) bool { return network.UUID == c.Query("destination") }) ||
				slices.ContainsFunc(swarm, func(network *models.SwarmDocker) bool { return network.UUID == c.Query("destination") })) {
			step = inertia.P("step", image, "type", c.Query("type"), "serverId", s.ID, "destination", c.Query("destination"), "clusterTarget", nil, "unavailable", nil)
		}
	}
	for _, s := range builders {
		builds = append(builds, inertia.P("id", s.ID, "name", s.Name, "settingsUrl", c.Path("server.show", "server_uuid", s.UUID)))
	}
	if step == nil {
		if step, err = targetStep(u, c.Query("type"), clusters); err != nil {
			return nil, err
		}
	}
	databaseTypes := []string{}
	for _, engine := range nodeengine.Engines {
		databaseTypes = append(databaseTypes, engine.Type)
	}
	return inertia.P("servers", offered, "buildServers", builds, "onlyBuildServerAvailable", len(servers) == 0 && len(builders) > 0,
		"clusters", clusterOptions(clusters), "clusterTypes", clusterBuilds, "clusterDatabaseTypes", databaseTypes, "initialStep", step), nil
}

// targetStep opens a link with a type on the step that selects the target. It is nil for an unknown type.
func targetStep(u *apiwrite.Unit, kind string, clusters []*clusterTarget) (any, error) {
	wanted, needsImage, err := newresource.PendingOf(u, kind, "")
	if err != nil || wanted == nil && !needsImage && !slices.Contains(createFlows, kind) {
		return nil, err
	}
	var unavailable any
	if template, err := templateOf(u, kind); err != nil {
		return nil, err
	} else if len(clusters) > 0 && template != nil {
		on, err := serviceClustersOf(u, clustersOf(clusters))
		if err != nil {
			return nil, err
		}
		reason, conflicts, err := on.reasons(template.Key)
		if err != nil {
			return nil, err
		}
		unavailable = inertia.P("reason", reason, "portReasons", append(inertia.P(), conflicts...))
	}
	return inertia.P("step", "targets", "type", kind, "serverId", nil, "destination", "", "clusterTarget", nil, "unavailable", unavailable), nil
}

var databaseImageRules = apiwrite.F("database_image", "nullable", "string", "max:255", apiwrite.RuleFunc(apiwrite.DockerImageFormat))

func Store(c *webauth.Context) (*webauth.Response, error) {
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
		at, err := findPlacement(newresource.Call(c, u), in.Text("destination"))
		if err != nil {
			return err
		}
		if at == nil {
			return webauth.NotFound
		}
		wanted, _, err := newresource.PendingOf(u, in.Text("type"), in.Text("database_image"))
		if err != nil {
			return err
		}
		if wanted == nil {
			return &webauth.Abort{Status: http.StatusUnprocessableEntity}
		}
		location, err = wanted.Create(c, u, p, at, in.Text("database_image"))
		return err
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", location))
}

// Choose is the end of the picker: it creates a database or a service, and opens the form of an application.
func Choose(c *webauth.Context) (*webauth.Response, error) {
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
	if !strings.HasPrefix(kind, newresource.OneClick) {
		kind = composephp.Slug(phpvalue.ASCIILower(kind))
	}
	location := ""
	err = c.Write(func(u *apiwrite.Unit) error {
		servers, _, err := newresource.UsableServers(c, u)
		if err != nil {
			return err
		}
		standaloneOnly := databases.IsEngine(kind) || strings.HasPrefix(kind, "one-click-service") || strings.HasPrefix(kind, "docker-compose-empty")
		selected := slices.IndexFunc(servers, func(s newresource.Server) bool {
			return s.ID == apiwrite.Int(in.Get("server_id")) && (!standaloneOnly || !s.Swarm())
		})
		if selected < 0 {
			return webauth.NotFound
		}
		networks, err := newresource.Networks(u, servers[selected].ID)
		if err != nil {
			return err
		}
		network := slices.IndexFunc(networks, func(n *apiwrite.Record) bool { return n.UUID() == in.Text("destination") })
		if network < 0 {
			return webauth.NotFound
		}
		at := &cloneresource.Destination{Record: networks[network], Server: servers[selected].Server}
		image := ""
		if newresource.ImageSteps[kind] != "" {
			if image = in.Text("database_image"); image == "" {
				return &webauth.Abort{Status: http.StatusUnprocessableEntity}
			}
		}
		wanted, _, err := newresource.PendingOf(u, kind, image)
		if err != nil {
			return err
		}
		if wanted != nil {
			location, err = wanted.Create(c, u, p, at, image)
			return err
		}
		if strings.HasPrefix(kind, newresource.OneClick) {
			return webauth.NotFound
		}
		location = c.Path("project.resource.create", p.Params()...) + "?type=" + url.PathEscape(kind) + "&destination=" + url.PathEscape(at.UUID()) +
			"&server_id=" + strconv.FormatInt(at.Server.ID, 10)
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

// devOnly is an example that a form starts with in development.
func devOnly(c *webauth.Context, value string) string {
	if c.App.Env == "local" {
		return value
	}
	return ""
}

// flowProps are the values that an application form starts with.
func flowProps(c *webauth.Context, u *apiwrite.Unit, p *places.Place, kind string) (any, error) {
	dev := func(value string) string { return devOnly(c, value) }
	switch kind {
	case dockerImage:
		return imageFlow(c, u, p)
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
		example, _ := os.ReadFile(filepath.Join(config.Get().Paths.Root, "templates", "test-database-detection.yaml"))
		return inertia.P("dockerComposeRaw", dev(string(example))), nil
	}
	return []any{}, nil
}
