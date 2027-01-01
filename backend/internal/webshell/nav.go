package webshell

import (
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/webauth"
)

// link is one entry of App\Support\Navigation.
type link struct {
	label, icon, brand string
	route, path        string // a route name, or a fixed path
	active             []string
	hidden, warning    bool
	section            bool // starts a section
	experimental       bool
	children           []link
}

func (l link) props(c *webauth.Context) inertia.Props {
	out := inertia.P("label", l.label)
	if l.icon != "" {
		out = out.With("icon", l.icon)
	}
	if l.brand != "" {
		out = out.With("brandIconUrl", c.URL("svgs/"+l.brand+".svg"))
	}
	href := l.path
	if l.route != "" {
		href = c.RouteURL(l.route)
	}
	return out.With("href", href).With("active", c.PathIs(l.active...)).With("warning", l.warning).With("sectionStart", l.section).With("experimental", l.experimental)
}

// navigation is Navigation::forRequest()->toArray().
func navigation(c *webauth.Context) (any, error) {
	if c.User == nil {
		return nil, nil
	}
	cloud := c.Cloud()
	plan, err := c.Plan()
	if err != nil {
		return nil, err
	}
	workspace := !cloud || plan.Active
	// A team of Coolify Cloud without a plan has only this entry.
	var subscription any
	if !workspace {
		route := "subscription.index"
		if plan.Ending {
			route = "subscription.show"
		}
		subscription = inertia.P("href", c.RouteURL(route), "active", c.PathIs("subscription*"), "canDeleteTeam", len(c.User.Teams()) > 1,
			"isTeamOwner", c.Team != nil && c.Team.Role == "owner")
	}
	var admin any
	if c.User.ID == 0 && (cloud || c.App.Env == "local") {
		admin = inertia.P("label", "Admin", "icon", "fire", "href", c.RouteURL("admin.index"), "active", c.PathIs("admin"))
	}
	sections, submenu := []inertia.Props{}, any(nil)
	if workspace && c.Team != nil {
		links, err := navigationLinks(c)
		if err != nil {
			return nil, err
		}
		for _, section := range links {
			items := []inertia.Props{}
			for _, item := range section.children {
				if item.hidden {
					continue
				}
				if item.children == nil {
					items = append(items, item.props(c))
					continue
				}
				children, active, warning := []inertia.Props{}, false, false
				for _, child := range item.children {
					if child.hidden {
						continue
					}
					children = append(children, child.props(c))
					active, warning = active || c.PathIs(child.active...), warning || child.warning
				}
				if len(children) == 0 {
					continue
				}
				if active && submenu == nil {
					submenu = item.label
				}
				items = append(items, inertia.P("label", item.label, "icon", item.icon, "href", children[0].Get("href"),
					"active", active, "warning", warning, "sectionStart", item.section, "experimental", item.experimental, "children", children))
			}
			if len(items) > 0 {
				sections = append(sections, inertia.P("label", section.label, "items", items))
			}
		}
	}
	return inertia.P("showWorkspace", workspace, "sections", sections, "activeSubmenu", submenu, "admin", admin, "subscription", subscription), nil
}

func navigationLinks(c *webauth.Context) ([]link, error) {
	access, err := c.MenuAccess()
	if err != nil {
		return nil, err
	}
	wide, admin, owner, instance := access.WholeTeam(), c.Team.Admin(), c.Team.Role == "owner", c.User.InstanceAdmin()
	projects, environments := wide, wide
	if !wide {
		if projects, environments, err = access.ReadsAny(c, c.App.DB); err != nil {
			return nil, err
		}
	}
	nodes := false
	if wide {
		if nodes, err = clusternode.Enabled(c); err != nil {
			return nil, err
		}
	}
	weak := false
	if wide {
		if weak, err = weakKeys(c); err != nil {
			return nil, err
		}
	}
	var postgres *Postgres
	if wide && instance {
		if postgres, err = InstancePostgres(c); err != nil {
			return nil, err
		}
	}
	servers := "Servers"
	if nodes {
		servers = "Servers & Clusters"
	}
	return []link{
		{label: "Workspace", children: []link{
			{label: "Dashboard", icon: "dashboard", path: "/", active: []string{"/", "dashboard/*", "canvas"}},
			{label: "Projects", icon: "projects", route: "project.index", active: []string{"projects", "projects/*", "project/*"}},
			{label: "Monitoring", icon: "graph", children: []link{
				{label: "Analytics", icon: "analytics", route: "analytics", active: []string{"analytics"}, hidden: !wide},
				{label: "Metrics", icon: "graph", route: "metrics", active: []string{"metrics"}, hidden: !wide},
			}},
			{label: "Deployments", icon: "time-back", route: "deployments.index", active: []string{"deployments"}, hidden: !wide},
			{label: "Terminal", icon: "browser-terminal", route: "terminal", active: []string{"terminal*"}, hidden: !wide || !admin},
		}},
		{label: "Infrastructure", children: []link{
			{label: servers, icon: "servers", path: "/servers", active: []string{"server/*", "servers", "servers/*", "cluster/*", "cluster-server/*"}, hidden: !wide, experimental: nodes},
			{label: "Integrations", icon: "link", hidden: !wide, children: []link{
				{label: "Sources", icon: "sources", route: "source.all", active: []string{"sources", "source/*"}},
				{label: "Destinations", icon: "destinations", route: "destination.index", active: []string{"destinations", "destination/*"}},
				{label: "Registries", icon: "layers", route: "registries.index", active: []string{"registries"}, hidden: !admin},
				{label: "Storage", icon: "storages", route: "storage.index", active: []string{"storages", "storages/*"}},
			}},
			{label: "Shared Variables", icon: "variables", children: []link{
				{label: "Overview", icon: "dashboard", route: "shared-variables.index", active: []string{"shared-variables"}, hidden: !wide},
				{label: "Team", icon: "teams", route: "shared-variables.team.index", active: []string{"shared-variables/team*"}, hidden: !wide},
				{label: "Projects", icon: "projects", route: "shared-variables.project.index", active: []string{"shared-variables/projects", "shared-variables/project/*"}, hidden: !projects},
				{label: "Environments", icon: "layers", route: "shared-variables.environment.index", active: []string{"shared-variables/environments*"}, hidden: !environments},
				{label: "Servers", icon: "servers", route: "shared-variables.server.index", active: []string{"shared-variables/servers", "shared-variables/server/*"}, hidden: !wide},
			}},
		}},
		{label: "Manage", children: []link{
			{label: "Team", icon: "teams", hidden: !wide, children: []link{
				{label: "General", icon: "settings", route: "team.index", active: []string{"team"}},
				{label: "Members", icon: "teams", route: "team.member.index", active: []string{"team/members*"}},
				{label: "Audit log", icon: "time-back", route: "team.audit-log", active: []string{"team/audit-log"}, hidden: !admin},
				{label: "Image Scanning", icon: "shield-alert", route: "team.image-scanning", active: []string{"team/image-scanning"}},
				{label: "Admin View", icon: "admin", route: "team.admin-view", active: []string{"team/admin"}, hidden: !instance},
				{label: "Danger Zone", icon: "danger", route: "team.danger-zone", active: []string{"team/danger"}, hidden: !owner, section: true},
			}},
			{label: "Notifications", icon: "notifications", hidden: !wide, children: []link{
				{label: "Email", icon: "mail", route: "notifications.email", active: []string{"notifications/email"}},
				{label: "Discord", brand: "discord", route: "notifications.discord", active: []string{"notifications/discord"}},
				{label: "Telegram", brand: "telegram", route: "notifications.telegram", active: []string{"notifications/telegram"}},
				{label: "Slack", brand: "slack", route: "notifications.slack", active: []string{"notifications/slack"}},
				{label: "Pushover", brand: "pushover", route: "notifications.pushover", active: []string{"notifications/pushover"}},
				{label: "Ntfy", brand: "ntfy-mono", route: "notifications.ntfy", active: []string{"notifications/ntfy"}},
				{label: "Gotify", brand: "gotify", route: "notifications.gotify", active: []string{"notifications/gotify"}},
				{label: "Webhook", icon: "destinations", route: "notifications.webhook", active: []string{"notifications/webhook"}},
			}},
			{label: "Keys & Tokens", icon: "keys", children: []link{
				{label: "Private Keys", icon: "keys", route: "security.private-key.index", active: []string{"security/private-key*"}, hidden: !wide, warning: weak},
				{label: "API Tokens", icon: "code", route: "security.api-tokens", active: []string{"security/api-tokens"}},
				{label: "Cloud Tokens", icon: "cloud", route: "security.cloud-tokens", active: []string{"security/cloud-tokens*"}, hidden: !wide || !admin, section: true},
				{label: "Integration Tokens", icon: "network", route: "security.integration-tokens", active: []string{"security/integration-tokens"}, hidden: !wide || !admin},
				{label: "Registry Credentials", icon: "keys", route: "security.registry-credentials", active: []string{"security/registry-credentials"}, hidden: !wide || !admin || !nodes},
				{label: "Cloud-Init Scripts", icon: "file-content", route: "security.cloud-init-scripts", active: []string{"security/cloud-init-scripts*"}, hidden: !wide || !admin, section: true},
			}},
			{label: "Subscription", icon: "subscription", route: "subscription.show", active: []string{"subscription*"}, hidden: !wide || !admin || !c.Cloud()},
			{label: "Tags", icon: "tags", route: "tags.show", active: []string{"tags*", "canvas/tags"}, hidden: !wide},
			{label: "Settings", icon: "settings", hidden: !wide || !instance, children: []link{
				{label: "General", icon: "settings", route: "settings.index", active: []string{"settings"}},
				{label: "Advanced", icon: "grid", route: "settings.advanced", active: []string{"settings/advanced"}},
				{label: "Updates", icon: "refresh3", route: "settings.updates", active: []string{"settings/updates"}, warning: postgres.NeedsUpgrade()},
				{label: "Image Scanning", icon: "shield-alert", route: "settings.image-scanning", active: []string{"settings/image-scanning"}},
				{label: "Workers", icon: "servers", route: "settings.workers", active: []string{"settings/workers"}, experimental: true},
				{label: "Authentication", icon: "keys", route: "settings.oauth", active: []string{"settings/oauth*"}, section: true},
				{label: "Email", icon: "mail", route: "settings.email", active: []string{"settings/email*"}},
				{label: "Backup", icon: "database", route: "settings.backup", active: []string{"settings/backup"}},
				{label: "Cluster trust", icon: "shield-star", route: "settings.node-trust", active: []string{"settings/cluster-trust"}, hidden: !nodes},
			}},
		}},
	}, nil
}

// Sections of the breadcrumb by route name, from ShellBreadcrumbs::context(). The first match counts.
var sections = []struct {
	label, route string
	names        []string
}{
	{"Dashboard", "dashboard", []string{"dashboard", "security", "vulnerabilities", "backups", "usage"}},
	{"Projects", "project.index", []string{"project.index", "project.canvas.index"}},
	{"Terminal", "terminal", []string{"terminal"}},
	{"Servers", "server.index", []string{"server.*", "node-cluster.*", "node.*"}},
	{"Sources", "source.all", []string{"source.*"}},
	{"Destinations", "destination.index", []string{"destination.*"}},
	{"Registries", "registries.index", []string{"registries.*"}},
	{"Storage", "storage.index", []string{"storage.*"}},
	{"Shared Variables", "shared-variables.index", []string{"shared-variables.*"}},
	{"Team", "team.index", []string{"team.*"}},
	{"Notifications", "notifications.email", []string{"notifications.*"}},
	{"Keys & Tokens", "security.private-key.index", []string{"security.*"}},
	{"Tags", "tags.show", []string{"tags.*"}},
	{"Settings", "settings.index", []string{"settings.*"}},
	{"Profile", "profile", []string{"profile*"}},
	{"Admin", "admin.index", []string{"admin.*"}},
}
