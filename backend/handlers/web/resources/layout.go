package resources

import (
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/vulnerabilities"
	"app/models"
)

// NixpacksDeprecated is config('deprecations.nixpacks').
const NixpacksDeprecated = "Nixpacks is deprecated and is in maintenance mode upstream. We recommend Railpack, the successor of Nixpacks, for new and existing applications."

// Layout is ResourceLayout::props(): the sidebar, the heading and the state around every page of a resource.
func Layout(p *Page, route string) (inertia.Props, error) {
	menu, err := p.menu(route)
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	live, err := Live(p)
	if err != nil {
		return nil, err
	}
	link, err := p.ConfigLink()
	if err != nil {
		return nil, err
	}
	template := any(nil)
	if p.Type == "service" && route != "project.service.template" {
		shown, err := p.templateBadge()
		if err != nil {
			return nil, err
		}
		if shown {
			template = inertia.P("label", apiwrite.Headline(p.Record.Text("service_type")), "href", p.Link("template"), "dismiss", p.Link("template.dismiss"))
		}
	}
	endpoint := func(name string, more ...string) string {
		return p.Path("resource.layout."+name, append([]string{"type", p.Type, "uuid", p.Record.UUID()}, more...)...)
	}
	healthcheck := any(nil)
	if p.Type != "service" {
		healthcheck = p.Link("healthcheck")
	}
	deploy := p.Place.Allows("deploy")
	return inertia.P(
		"type", p.Type,
		"uuid", p.Record.UUID(),
		"name", p.Record.Text("name"),
		"menu", menu,
		"searchItems", p.searchItems(menu),
		"canDeploy", deploy,
		"canUpdate", update,
		"canStop", deploy,
		"live", live,
		"configLink", link,
		"templateUpdate", template,
		"texts", inertia.P(
			"dockerCleanup", "Run Docker Cleanup (remove unused images and builder cache).",
			"nonPersistent", "All non-persistent data will be deleted.",
			"serviceStop", "This service will be stopped.",
			"nixpacksDeprecated", NixpacksDeprecated),
		"urls", inertia.P(
			"status", endpoint("status"),
			"check", endpoint("check"),
			"star", endpoint("star"),
			"action", endpoint("action", "action", "__action__"),
			"activity", strings.TrimSuffix(endpoint("status"), "/status")+"/activity",
			"healthcheck", healthcheck,
			"environmentVariables", p.Link("environment-variables"),
			"configuration", p.Link("configuration"))), nil
}

// configURL is the "Config as code" page of the environment, or nil for a user who cannot open it.
func (p *Page) configURL() any {
	if !p.Access.Allows("read", p.Project.UUID, p.Environment.UUID, "") {
		return nil
	}
	return p.Path("project.environment.configuration", "project_uuid", p.Project.UUID, "environment_uuid", p.Environment.UUID)
}

// ConfigLink is ConfigLinkProps::of(): the coolify.json file that manages the resource, or nil.
func (p *Page) ConfigLink() (any, error) {
	link, err := p.configLink()
	if err != nil || link == nil {
		return nil, err
	}
	url := p.configURL()
	if url == nil {
		return inertia.P("isGit", link.Mode == "git", "filePath", nil, "repository", nil, "branch", nil, "commit", nil, "url", nil), nil
	}
	commit := any(nil)
	if link.LastAppliedRevisionID != nil {
		revision, err := models.Find[models.EnvironmentConfigRevision](p.Unit.Ctx, *link.LastAppliedRevisionID)
		if err != nil {
			return nil, err
		}
		if revision != nil {
			if sha := phpvalue.OrEmpty(revision.CommitSha); phpvalue.Truthy(sha) {
				commit = sha[:min(7, len(sha))]
			}
		}
	}
	return inertia.P("isGit", link.Mode == "git", "filePath", link.FilePath, "repository", link.Repository, "branch", link.Branch,
		"commit", commit, "url", url), nil
}

// templateBadge is TemplateUpdateChecker::showBadge().
func (p *Page) templateBadge() (bool, error) {
	name := p.Record.Text("service_type")
	if name == "" {
		return false, nil
	}
	templates, err := composestore.Templates(p.Unit)
	if err != nil || templates[name] == nil {
		return false, err
	}
	hash := compose.Fingerprint(templates[name].Compose)
	return hash != "" && p.Record.Raw("template_reference_hash") != any(hash) && p.Record.Raw("template_dismissed_hash") != any(hash), nil
}

// menuItem is one page in the sidebar.
type menuItem struct {
	label, route, icon string
	hidden             bool
	// prefix marks the item active on every route that starts with it.
	prefix                     string
	security, badge, attention any
	sections                   []menuSection
}

type menuSection struct{ id, label string }

type menuGroup struct {
	name   string
	labels []string
}

func (p *Page) menu(route string) ([]inertia.Props, error) {
	security, err := vulnerabilities.StoredStatus(p.R, p.App.DB, p.TeamID, p.Type, p.Record.UUID())
	if err != nil {
		return nil, err
	}
	var items []menuItem
	var groups []menuGroup
	terminal := p.Context.Team != nil && p.Context.Team.Admin() // The gate canAccessTerminal.
	switch p.Type {
	case "application":
		items, err = p.applicationMenu(terminal, security)
		groups = applicationGroups
	case "database":
		items, groups = p.databaseMenu(terminal, security), databaseGroups
	default:
		items, err = p.serviceMenu(terminal, security)
		groups = serviceGroups
	}
	if err != nil {
		return nil, err
	}
	menu := []inertia.Props{}
	for _, group := range groups {
		shown := []inertia.Props{}
		for _, label := range group.labels {
			i := slices.IndexFunc(items, func(item menuItem) bool { return item.label == label })
			item := items[i]
			name := "project." + p.Type + "." + item.route
			if item.hidden || p.Type == "application" && !p.hasPage(name) {
				continue
			}
			sections := []inertia.Props{}
			for _, section := range item.sections {
				sections = append(sections, inertia.P("id", section.id, "label", section.label))
			}
			shown = append(shown, inertia.P("key", name, "label", label, "href", p.routePath(name), "icon", item.icon,
				"active", route == name || item.prefix != "" && strings.HasPrefix(route, "project."+p.Type+"."+item.prefix),
				"navigate", true, "experimental", label == "Files", "security", item.security, "badge", item.badge, "attention", item.attention, "sections", sections))
		}
		if len(shown) > 0 {
			menu = append(menu, inertia.P("group", group.name, "items", shown))
		}
	}
	return menu, nil
}

var applicationGroups = []menuGroup{
	{"Settings", []string{"General", "Domains", "Environment Variables", "Persistent Storage", "Advanced", "Swarm", "Healthcheck"}},
	{"Observe & troubleshoot", []string{"Runtime Logs", "Deployment Logs", "Terminal", "Files", "Metrics", "Analytics", "Security"}},
	{"Deploy", []string{"Git Source", "Scaling", "Preview Deployments"}},
	{"Automation", []string{"Scheduled Tasks", "Webhooks", "Backups"}},
	{"Operations", []string{"Resource Operations", "Maintenance Mode", "Resource Limits", "Rollback", "Tags"}},
	{"Danger Zone", []string{"Danger Zone"}},
}

func (p *Page) applicationMenu(terminal bool, security string) ([]menuItem, error) {
	host, err := p.Host()
	if err != nil {
		return nil, err
	}
	open, dismissed, err := p.recommendations()
	if err != nil {
		return nil, err
	}
	swarm, pack, git := host != nil && host.Swarm, p.Record.Text("build_pack"), p.gitBased()
	isCompose := pack == "dockercompose"
	attention := any(nil)
	if n := len(open); n > 0 {
		text := " recommendations"
		if n == 1 {
			text = " recommendation"
		}
		attention = strconv.Itoa(n) + text
	}
	general := []menuSection{{"application-details-section", "Application details"}, {"access-section", "Access"}, {"build-pipeline-section", "Build & deploy"}}
	if len(open)+len(dismissed) > 0 {
		general = slices.Insert(general, 0, menuSection{"recommendations-section", "Recommendations"})
	}
	if !isCompose {
		general = append(general, menuSection{"container-section", "Container"})
	}
	previews := []menuSection{{"preview-template-section", "URL template"}}
	if pack == "dockerimage" {
		previews = append(previews, menuSection{"manual-preview-section", "Manual preview"})
	}
	previews = append(previews, menuSection{"preview-deployments-section", "Deployments"})
	return []menuItem{
		{label: "General", route: "configuration", icon: "settings", attention: attention, sections: general},
		{label: "Domains", route: "domains", icon: "globe"},
		{label: "Advanced", route: "advanced", icon: "grid", sections: []menuSection{{"advanced-build-section", "Build & deploy"},
			{"advanced-container-section", "Container"}, {"advanced-proxy-section", "Proxy"}}},
		{label: "Swarm", route: "swarm", icon: "destinations", hidden: !swarm},
		{label: "Environment Variables", route: "environment-variables", icon: "variables"},
		{label: "Persistent Storage", route: "persistent-storage", icon: "storages"},
		{label: "Backups", route: "backup.index", icon: "database", prefix: "backup"},
		{label: "Terminal", route: "command", icon: "browser-terminal", hidden: swarm || !terminal},
		{label: "Files", route: "files", icon: "folder", hidden: swarm || !terminal},
		{label: "Deployment Logs", route: "deployment.index", icon: "time-back", prefix: "deployment", badge: "deployment"},
		{label: "Runtime Logs", route: "logs", icon: "unordered-list"},
		{label: "Git Source", route: "source", icon: "sources", hidden: !git},
		{label: "Scaling", route: "scaling", icon: "servers", badge: "servers"},
		{label: "Scheduled Tasks", route: "scheduled-tasks.show", icon: "calendar", prefix: "scheduled-tasks"},
		{label: "Webhooks", route: "webhooks", icon: "webhook", sections: []menuSection{{"deploy-webhook-section", "Deploy webhook"},
			{"manual-git-webhooks-section", "Manual Git webhooks"}}},
		{label: "Preview Deployments", route: "preview-deployments", icon: "eye", hidden: !git && pack != "dockerimage", sections: previews},
		{label: "Healthcheck", route: "healthcheck", icon: "feedback", hidden: isCompose},
		{label: "Rollback", route: "rollback", icon: "time-back"},
		{label: "Resource Limits", route: "resource-limits", icon: "cpu", hidden: isCompose},
		{label: "Resource Operations", route: "resource-operations", icon: "server-update", sections: []menuSection{{"clone-resource-section", "Clone resource"},
			{"move-resource-section", "Move resource"}}},
		{label: "Maintenance Mode", route: "maintenance", icon: "bandage"},
		{label: "Metrics", route: "metrics", icon: "graph"},
		{label: "Analytics", route: "analytics", icon: "analytics"},
		{label: "Security", route: "vulnerabilities", icon: "shield-alert", security: security},
		{label: "Tags", route: "tags", icon: "tags"},
		{label: "Danger Zone", route: "danger", icon: "danger"},
	}, nil
}

var databaseGroups = []menuGroup{
	{"Settings", []string{"General", "Environment Variables", "Persistent Storage", "Healthcheck"}},
	{"Observe & troubleshoot", []string{"Runtime Logs", "Terminal", "Files", "Metrics", "Security"}},
	{"Deploy", []string{"Servers"}},
	{"Automation", []string{"Webhooks", "Backups"}},
	{"Operations", []string{"Resource Operations", "Resource Limits", "Tags"}},
	{"Danger Zone", []string{"Danger Zone"}},
}

func (p *Page) databaseMenu(terminal bool, security string) []menuItem {
	kind := p.Record.Model.Type
	general := []menuSection{{"database-details-section", "Database details"}}
	if kind != "standalone_sqlite" {
		general = append(general, menuSection{"access-section", "Access"})
	}
	general = append(general, menuSection{"container-section", "Container"})
	if kind == "standalone_postgresql" {
		general = append(general, menuSection{"initialization-scripts-section", "Initialization scripts"})
	}
	return []menuItem{
		{label: "General", route: "configuration", icon: "settings", sections: general},
		{label: "Environment Variables", route: "environment-variables", icon: "variables"},
		{label: "Persistent Storage", route: "persistent-storage", icon: "storages"},
		{label: "Backups", route: "backup.index", icon: "database", prefix: "backup",
			hidden: slices.Contains([]string{"standalone_redis", "standalone_dragonfly", "standalone_keydb"}, kind)},
		{label: "Servers", route: "servers", icon: "servers"},
		{label: "Runtime Logs", route: "logs", icon: "unordered-list"},
		{label: "Terminal", route: "command", icon: "browser-terminal", hidden: !terminal},
		{label: "Files", route: "files", icon: "folder", hidden: !terminal},
		{label: "Webhooks", route: "webhooks", icon: "webhook"},
		{label: "Healthcheck", route: "healthcheck", icon: "feedback"},
		{label: "Resource Limits", route: "resource-limits", icon: "cpu"},
		{label: "Resource Operations", route: "resource-operations", icon: "server-update"},
		{label: "Metrics", route: "metrics", icon: "graph"},
		{label: "Security", route: "vulnerabilities", icon: "shield-alert", security: security},
		{label: "Tags", route: "tags", icon: "tags"},
		{label: "Danger Zone", route: "danger", icon: "danger"},
	}
}

var serviceGroups = []menuGroup{
	{"Settings", []string{"General", "Template", "Domains", "Environment Variables", "Persistent Storage"}},
	{"Observe & troubleshoot", []string{"Runtime Logs", "Terminal", "Files", "Analytics", "Security"}},
	{"Automation", []string{"Scheduled Tasks", "Webhooks", "Backups"}},
	{"Operations", []string{"Resource Operations", "Maintenance Mode", "Tags"}},
	{"Danger Zone", []string{"Danger Zone"}},
}

func (p *Page) serviceMenu(terminal bool, security string) ([]menuItem, error) {
	outdated, err := p.templateBadge()
	if err != nil {
		return nil, err
	}
	missing, err := p.missingVariables()
	if err != nil {
		return nil, err
	}
	attention, badge := any(nil), any(nil)
	if outdated {
		attention = "Template update available"
	}
	if len(missing) > 0 {
		badge = "missing-env"
	}
	return []menuItem{
		{label: "General", route: "configuration", icon: "settings"},
		{label: "Template", route: "template", icon: "server-update", hidden: !phpvalue.Filled(p.Record.Text("service_type")), attention: attention},
		{label: "Domains", route: "domains", icon: "globe"},
		{label: "Environment Variables", route: "environment-variables", icon: "variables", badge: badge},
		{label: "Persistent Storage", route: "storages", icon: "storages"},
		{label: "Backups", route: "volume-backups.index", icon: "database", prefix: "volume-backups"},
		{label: "Runtime Logs", route: "logs", icon: "unordered-list"},
		{label: "Terminal", route: "command", icon: "browser-terminal", hidden: !terminal},
		{label: "Files", route: "files", icon: "folder", hidden: !terminal},
		{label: "Analytics", route: "analytics", icon: "analytics"},
		{label: "Scheduled Tasks", route: "scheduled-tasks.show", icon: "calendar", prefix: "scheduled-tasks"},
		{label: "Webhooks", route: "webhooks", icon: "webhook"},
		{label: "Resource Operations", route: "resource-operations", icon: "server-update"},
		{label: "Maintenance Mode", route: "maintenance", icon: "bandage"},
		{label: "Security", route: "vulnerabilities", icon: "shield-alert", security: security},
		{label: "Tags", route: "tags", icon: "tags"},
		{label: "Danger Zone", route: "danger", icon: "danger"},
	}, nil
}

// searchItems is settingsSearchItems() for the command palette.
func (p *Page) searchItems(menu []inertia.Props) []inertia.Props {
	items := []inertia.Props{}
	add := func(label, breadcrumb, href, fragment string) {
		items = append(items, inertia.P("label", label, "breadcrumb", breadcrumb, "search_text", label+" "+breadcrumb, "href", p.URL(href)+fragment, "navigate", true))
	}
	for _, group := range menu {
		name := group.Get("group").(string)
		for _, item := range group.Get("items").([]inertia.Props) {
			label, href := item.Get("label").(string), item.Get("href").(string)
			add(label, name, href, "")
			for _, section := range item.Get("sections").([]inertia.Props) {
				add(section.Get("label").(string), name+" · "+label, href, "#"+section.Get("id").(string))
			}
		}
	}
	return items
}

// Breadcrumbs is ResourceLayout::breadcrumbs(): the switchers for the project, the environment and the resource.
func Breadcrumbs(p *Page) (inertia.Props, error) {
	projects, err := models.ListOwned[models.Project](p.Unit.Ctx, p.Context.Team.ID, "id", "true")
	if err != nil {
		return nil, err
	}
	environments, err := models.List[models.Environment](p.Unit.Ctx, "ctid", "project_id=$1", p.Project.ID)
	if err != nil {
		return nil, err
	}
	crumb := func(label any, uuid, href string, active bool) inertia.Props {
		return inertia.P("label", label, "uuid", uuid, "href", href, "active", active)
	}
	access := p.Place.Access
	projectItems, environmentItems, resources := []inertia.Props{}, []inertia.Props{}, []inertia.Props{}
	for _, project := range projects {
		if access.OpensProject(project.UUID) {
			projectItems = append(projectItems, crumb(project.Name, project.UUID, p.Path("project.show", "project_uuid", project.UUID), project.ID == p.Project.ID))
		}
	}
	for _, environment := range environments {
		if access.OpensEnvironment(p.Project.UUID, environment.UUID) {
			environmentItems = append(environmentItems, crumb(environment.Name, environment.UUID,
				p.Path("project.resource.index", "project_uuid", p.Project.UUID, "environment_uuid", environment.UUID), environment.ID == p.Environment.ID))
		}
	}
	for _, kind := range slices.Concat([]string{"application"}, apiwrite.Databases, []string{"service"}) {
		rows, err := p.Unit.List(kind, "ctid", "environment_id=$1", p.Environment.ID)
		if err != nil {
			return nil, err
		}
		shown := kind
		if kind != "application" && kind != "service" {
			shown = "database"
		}
		for _, rec := range rows {
			if access.Allows("read", p.Project.UUID, p.Environment.UUID, rec.UUID()) {
				resources = append(resources, crumb(rec.Text("name"), rec.UUID(), p.Path("project."+shown+".configuration", "project_uuid", p.Project.UUID,
					"environment_uuid", p.Environment.UUID, shown+"_uuid", rec.UUID()), rec.UUID() == p.Record.UUID()))
			}
		}
	}
	slices.SortStableFunc(resources, func(a, b inertia.Props) int {
		return php.Compare(phpvalue.ASCIILower(a.Get("label").(string)), phpvalue.ASCIILower(b.Get("label").(string)))
	})
	return inertia.P("context", nil, "switchers", []inertia.Props{
		inertia.P("title", "Projects", "label", p.Project.Name, "uuid", p.Project.UUID, "items", projectItems, "status", nil),
		inertia.P("title", "Environments", "label", p.Environment.Name, "uuid", p.Environment.UUID, "items", environmentItems, "status", nil, "variant", "plain"),
		inertia.P("title", "Resources", "label", p.Record.Text("name"), "uuid", p.Record.UUID(), "items", resources, "status", nil, "metaSlot", "resource-breadcrumb-meta"),
	}), nil
}
