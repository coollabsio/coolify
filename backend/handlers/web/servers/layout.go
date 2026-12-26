package servers

import (
	"database/sql"
	"maps"
	"net/netip"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/webaction"
	"app/internal/webauth"
)

// Layout is ServerLayout::props(): the serverLayout and navContext props of a server page. page is the route name of the
// page. A form action that answers with a page passes the name of that page.
func Layout(c *webauth.Context, s *Server, page string) (inertia.Props, error) {
	menu, err := s.menu(c)
	if err != nil {
		return nil, err
	}
	switcher, err := switcher(c, page)
	if err != nil {
		return nil, err
	}
	status, err := Status(c, s)
	if err != nil {
		return nil, err
	}
	var starred bool
	if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM stars WHERE user_id=$1 AND starrable_type=$2 AND starrable_id=$3)`,
		c.User.ID, webaction.ServerClass, s.ID).Scan(&starred); err != nil {
		return nil, err
	}
	show := func(route string) string { return c.Path(route, "server_uuid", s.UUID) }
	layout := func(route string) string { return c.Path("server.layout."+route, "uuid", s.UUID) }
	return inertia.P(
		"serverLayout", inertia.P(
			"uuid", s.UUID, "name", s.Name, "isCoolifyHost", s.ID == 0, "menu", menu, "searchItems", searchItems(c, menu), "switcher", switcher,
			"status", status, "canManageProxy", s.Admin(c),
			"showProxyActions", page == "server.proxy" || strings.HasPrefix(page, "server.proxy."), "starred", starred,
			"urls", inertia.P("show", show("server.show"), "proxy", show("server.proxy"), "sentinel", show("server.sentinel"),
				"status", layout("status"), "star", layout("star"), "proxyStart", layout("proxy.start"), "proxyRestart", layout("proxy.restart"),
				"proxyStop", layout("proxy.stop"), "proxyCheck", layout("proxy.check"),
				"activity", strings.TrimSuffix(layout("status"), "/status")+"/activity"),
		),
		"navContext", []inertia.Props{inertia.P("depth", 0, "label", "Servers", "backTitle", "Back to the main menu", "name", s.Name)},
	), nil
}

// Render answers with a page inside the server frame. props has the title and the props of the page.
func Render(c *webauth.Context, s *Server, page, component string, props inertia.Props) (*webauth.Response, error) {
	layout, err := Layout(c, s, page)
	if err != nil {
		return nil, err
	}
	return c.Render(component, append(props, layout...))
}

// Toast is flashToast(). description is HTML: escape each value in it.
func Toast(c *webauth.Context, kind, description string) {
	title := "Error"
	if kind == "success" {
		title = "Success"
	}
	c.Flash("toast", apiwrite.M("type", kind, "title", title, "description", description))
}

// RenderAs is pageRequest(): the next Render shows the page of the server, also when a form action sends it.
func RenderAs(c *webauth.Context, s *Server, page string) {
	c.RenderAs(c.Path(page, "server_uuid", s.UUID))
}

// Status is ServerLayout::status().
func Status(c *webauth.Context, s *Server) (inertia.Props, error) {
	var proxyStatus any = "unknown"
	if status := s.Proxy.Get("status"); status != nil {
		proxyStatus = status
	}
	now := c.App.Now()
	since, timeout := s.SentinelUpdated, s.SentinelWait()
	if s.SentinelWaiting.Valid {
		since, timeout = s.SentinelWaiting.Time, s.firstReport()
	}
	var expires, dashboard any
	enabled, functional, proxySet := s.SentinelEnabled(), s.Functional(), s.ProxySet()
	if enabled {
		expires = max(0, (since.Add(timeout).Unix()-now.Unix())*1000)
	}
	if proxyStatus == "running" {
		cached, err := c.App.Cached(c, "server:"+strconv.FormatInt(s.ID, 10)+":traefik:dashboard_available")
		if value, parsed := phpserialize.Parse(cached); err == nil && parsed == nil && value.Truthy() {
			host := s.IP
			if s.ID == 0 {
				if host, err = baseIP(c); err != nil {
					return nil, err
				}
			}
			dashboard = "http://" + hostForURL(host) + ":8080"
		}
	}
	p384, known := s.p384Certificates()
	return inertia.P(
		"functional", functional, "proxySet", proxySet, "proxyStatus", proxyStatus,
		"proxyConfigurationPending", proxySet && s.pendingProxyConfiguration(),
		"proxyCertificatesNeedReset", known && !p384,
		"traefikOutdated", s.TraefikOutdated(),
		"showSentinelStatus", functional && enabled && s.Admin(c),
		"sentinelEnabled", enabled, "sentinelStatus", s.SentinelStatus(now), "sentinelExpiresInMilliseconds", expires,
		"traefikDashboardUrl", dashboard, "hostKeyPending", s.PendingHostKey.Valid && filled(s.PendingHostKey.String),
	), nil
}

// baseIP is base_ip().
func baseIP(c *webauth.Context) (string, error) {
	if c.App.Env == "local" {
		return "localhost", nil
	}
	var v4, v6 sql.NullString
	err := c.App.DB.QueryRowContext(c, `SELECT public_ipv4,public_ipv6 FROM instance_settings WHERE id=0`).Scan(&v4, &v6)
	for _, ip := range []string{v4.String, v6.String} {
		if ip != "" && ip != "0" {
			return ip, err
		}
	}
	return "localhost", err
}

// hostForURL is formatHostForUrl().
func hostForURL(host string) string {
	host = cloudprovider.NormalizeIPAddress(host)
	if ip, err := netip.ParseAddr(host); err == nil && ip.Is6() && ip.Zone() == "" {
		return "[" + host + "]"
	}
	return host
}

// switcher links the servers of the current team to the same page.
func switcher(c *webauth.Context, page string) ([]inertia.Props, error) {
	rows, err := c.App.DB.QueryContext(c, `SELECT s.uuid,s.name,s.ip,COALESCE(t.is_reachable,false),COALESCE(t.is_usable,false),COALESCE(t.force_disabled,true)
 FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id WHERE s.team_id=$1 AND s.deleted_at IS NULL ORDER BY s.name`, c.Team.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	params := maps.Clone(c.Params)
	out := []inertia.Props{}
	for rows.Next() {
		item := &remote.Server{}
		if err := rows.Scan(&item.UUID, &item.Name, &item.IP, &item.Settings.Reachable, &item.Settings.Usable, &item.Settings.ForceDisabled); err != nil {
			return nil, err
		}
		params["server_uuid"] = item.UUID
		var pairs []string
		for name, value := range params {
			pairs = append(pairs, name, value)
		}
		out = append(out, inertia.P("uuid", item.UUID, "name", item.Name, "href", c.Path(page, pairs...), "functional", state.Functional(&serverstate.Server{Server: item})))
	}
	return out, rows.Err()
}

type menuItem struct {
	key, label, route, icon, group string
	hidden, disabled, experimental bool
	warning                        string // the text of the attention mark
	tracks                         string
	children                       []menuItem
}

const attention = "Needs attention"

func (s *Server) menu(c *webauth.Context) ([]inertia.Props, error) {
	weak, err := s.weakKey(c)
	if err != nil {
		return nil, err
	}
	swarm, err := teamUsesSwarm(c, s.TeamID)
	if err != nil {
		return nil, err
	}
	admin, offline, local, build := s.Admin(c), !s.Functional(), s.IsLocalhost(), s.IsBuild()
	mark := func(on bool, text string) string {
		if on {
			return text
		}
		return ""
	}
	_, _, cloud := s.provider()
	items := []menuItem{
		{key: "general", label: "General", route: "server.show", icon: "settings", group: "Settings"},
		{key: "advanced", label: "Advanced", route: "server.advanced", icon: "grid", group: "Settings", disabled: offline},
		{key: "private-key", label: "Private Key", route: "server.private-key", icon: "keys", group: "Settings", warning: mark(weak, attention)},
		{key: "cloud-provider-token", label: "Cloud Token", route: "server.cloud-provider-token", icon: "subscription", group: "Settings", hidden: !cloud},
		{key: "ca-certificate", label: "CA Certificate", route: "server.ca-certificate", icon: "file", group: "Settings", disabled: offline},
		{key: "security", label: "Security", route: "server.security", icon: "shield-alert", group: "Security", hidden: !admin,
			warning: mark(filled(s.PendingHostKey.String), "SSH host key change pending"), children: []menuItem{
				{key: "overview", label: "General", route: "server.security", icon: "settings"},
				{key: "patches", label: "Patching", route: "server.security.patches", icon: "refresh", hidden: offline},
				{key: "vulnerabilities", label: "Vulnerabilities", route: "server.security.vulnerabilities", icon: "shield-alert", hidden: offline},
			}},
		{key: "cloudflare-tunnel", label: "Cloudflare Tunnel", route: "server.cloudflare-tunnel", icon: "cloudflare", group: "Networking", hidden: local},
		{key: "proxy", label: "Proxy", route: "server.proxy", icon: "network", group: "Platform", hidden: s.SwarmWorker || build,
			warning: mark(s.TraefikOutdated(), attention), disabled: offline, tracks: "proxy", children: []menuItem{
				{key: "configuration", label: "Configuration", route: "server.proxy", icon: "settings"},
				{key: "dynamic-confs", label: "Dynamic Configurations", route: "server.proxy.dynamic-confs", icon: "sliders", hidden: !s.ProxySet()},
				{key: "certificates", label: "TLS Certificates", route: "server.proxy.certificates", icon: "shield-star", hidden: s.ProxyType() != "TRAEFIK"},
				{key: "logs", label: "Logs", route: "server.proxy.logs", icon: "file-content", hidden: !s.ProxySet()},
			}},
		{key: "sentinel", label: "Sentinel", route: "server.sentinel", icon: "shield-star", group: "Platform", hidden: s.IsSwarm() || !admin,
			disabled: offline, tracks: "sentinel", children: []menuItem{
				{key: "configuration", label: "Configuration", route: "server.sentinel", icon: "settings"},
				{key: "logs", label: "Logs", route: "server.sentinel.logs", icon: "file-content"},
			}},
		{key: "resources", label: "Resources", route: "server.resources", icon: "projects", group: "Platform", disabled: offline},
		{key: "terminal", label: "Terminal", route: "server.command", icon: "browser-terminal", group: "Operations", hidden: !c.Team.Admin(), disabled: offline},
		{key: "destinations", label: "Destinations", route: "server.destinations", icon: "destinations", group: "Networking", disabled: offline},
		{key: "swarm", label: "Swarm", route: "server.swarm", icon: "layers", group: "Networking", hidden: !s.IsSwarm() && (!swarm || build || s.Server.Settings.CloudflareTunnel)},
		{key: "docker-images", label: "Images", route: "server.docker-images", icon: "layers", group: "Operations", disabled: offline},
		{key: "docker-cleanup", label: "Docker Cleanup", route: "server.docker-cleanup", icon: "broom", group: "Operations", disabled: offline},
		{key: "github-runners", label: "GitHub Runners", route: "server.github-runners", icon: "play-circle", group: "Operations", hidden: local, experimental: true, disabled: offline},
		{key: "registries", label: "Registries", route: "server.registries", icon: "layers", group: "Operations", hidden: !admin, disabled: offline},
		{key: "log-drains", label: "Log Drains", route: "server.log-drains", icon: "notifications", group: "Operations", disabled: offline},
		{key: "metrics", label: "Metrics", route: "server.metrics", icon: "graph", group: "Operations", disabled: offline},
		{key: "analytics", label: "Analytics", route: "server.analytics", icon: "analytics", group: "Operations", hidden: s.IsSwarm() || build, disabled: offline},
		{key: "transfer", label: "Transfer", route: "server.transfer", icon: "arrow-right", group: "Operations", experimental: true, hidden: local || !admin, disabled: offline},
		{key: "danger", label: "Danger Zone", route: "server.delete", icon: "danger", group: "Danger Zone", hidden: s.ID == 0},
	}
	groups := []inertia.Props{}
	at := map[string]int{}
	for _, item := range items {
		if item.hidden {
			continue
		}
		children := []inertia.Props{}
		for _, child := range item.children {
			if !child.hidden {
				children = append(children, inertia.P("key", child.key, "label", child.label, "href", c.Path(child.route, "server_uuid", s.UUID), "icon", child.icon, "navigate", true))
			}
		}
		link := inertia.P("key", item.key, "route", item.route, "label", item.label, "href", c.Path(item.route, "server_uuid", s.UUID), "icon", item.icon,
			"group", item.group, "disabled", item.disabled, "warning", optional(item.warning), "experimental", item.experimental, "navigate", true,
			"tracks", optional(item.tracks), "children", children)
		i, known := at[item.group]
		if !known {
			i = len(groups)
			at[item.group] = i
			groups = append(groups, inertia.P("group", item.group, "items", []inertia.Props{}))
		}
		groups[i] = groups[i].With("items", append(groups[i].Get("items").([]inertia.Props), link))
	}
	return groups, nil
}

func optional(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// searchItems are the entries of the menu for the command palette.
func searchItems(c *webauth.Context, menu []inertia.Props) []inertia.Props {
	out := []inertia.Props{}
	add := func(item inertia.Props, breadcrumb string) {
		label := item.Get("label").(string)
		out = append(out, inertia.P("label", label, "breadcrumb", breadcrumb, "search_text", label+" "+breadcrumb,
			"href", c.URL(item.Get("href").(string)), "navigate", item.Get("navigate")))
	}
	for _, group := range menu {
		name := group.Get("group").(string)
		for _, item := range group.Get("items").([]inertia.Props) {
			if item.Get("disabled").(bool) {
				continue
			}
			add(item, name)
			for _, child := range item.Get("children").([]inertia.Props) {
				add(child, name+" · "+item.Get("label").(string))
			}
		}
	}
	return out
}

// teamUsesSwarm is Team::usesSwarm().
func teamUsesSwarm(c *webauth.Context, team int64) (swarm bool, err error) {
	err = c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM servers s WHERE s.team_id=$1 AND s.deleted_at IS NULL AND (
 EXISTS(SELECT 1 FROM server_settings t WHERE t.server_id=s.id AND (t.is_swarm_manager OR t.is_swarm_worker)) OR EXISTS(SELECT 1 FROM swarm_dockers d WHERE d.server_id=s.id)))`,
		team).Scan(&swarm)
	return swarm, err
}

// LayoutStatus is ServerLayoutController::status().
func LayoutStatus(c *webauth.Context) (*webauth.Response, error) {
	s, err := FindOwn(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	status, err := Status(c, s)
	if err != nil {
		return nil, err
	}
	return c.JSON(200, status)
}
