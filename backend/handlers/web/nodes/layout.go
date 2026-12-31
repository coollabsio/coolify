package nodes

import (
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodeadmin"
	"app/internal/webauth"
	"app/models"
)

// layoutProps is the nodeLayout and navContext props of a Node page.
func layoutProps(c *webauth.Context, node *models.Node) (inertia.Props, error) {
	access, err := c.AccessTo(node.TeamID)
	if err != nil {
		return nil, err
	}
	var cluster *models.NodeCluster
	if node.NodeClusterID != nil {
		cluster, err = models.FirstOwned[models.NodeCluster](c, node.TeamID, "", "id=$2", *node.NodeClusterID)
		if err != nil {
			return nil, err
		}
	}
	canViewCluster := cluster != nil && clusternode.View(access)
	var clusterProp any
	if canViewCluster {
		var href any
		if c.App.Serves("node-cluster.show") {
			href = c.Path("node-cluster.show", "cluster_uuid", cluster.UUID)
		}
		clusterProp = inertia.P("name", cluster.Name, "href", href)
	}
	release, err := nodeadmin.LatestRelease(c)
	if err != nil {
		return nil, err
	}
	menu, search := nodeMenu(c, node, cluster, canViewCluster, admin(c, node.TeamID), nodeadmin.NeedsUpgrade(node, release))
	return inertia.P(
		"nodeLayout", inertia.P(
			"uuid", node.UUID, "name", node.Name, "cluster", clusterProp, "status", nodeStatus(node),
			"menu", menu, "searchItems", search,
		),
		"navContext", []inertia.Props{inertia.P("depth", 0, "label", "Servers", "backTitle", "Back to the main menu", "name", nil)},
	), nil
}

func nodeStatus(node *models.Node) inertia.Props {
	switch {
	case !node.IsReachable:
		return inertia.P("status", "Unreachable", "type", "error")
	case !node.IsUsable:
		return inertia.P("status", "Not ready", "type", "warning")
	}
	return inertia.P("status", "Ready", "type", "success")
}

type nodeMenuItem struct {
	key, label, route, href, icon, group string
	disabled, navigate, warning, upgrade bool
}

// nodeMenu is NodeLayout::menuItems() and ClusterPageMenu::props(), without the pages that Go does not serve.
func nodeMenu(c *webauth.Context, node *models.Node, cluster *models.NodeCluster, canViewCluster, admin, needsUpgrade bool) ([]inertia.Props, []inertia.Props) {
	nodePath := func(route string) string { return c.Path(route, "node_uuid", node.UUID) }
	clusterHref := func(route, section string) string {
		if !canViewCluster || cluster == nil || !c.App.Serves(route) {
			return ""
		}
		return c.Path(route, "cluster_uuid", cluster.UUID) + section
	}
	items := []nodeMenuItem{
		{key: "general", label: "General", route: "node.show", icon: "settings", group: "Settings", navigate: true},
	}
	if c.App.Serves("node.internal-dns") {
		items = append(items, nodeMenuItem{key: "internal-dns", label: "Internal DNS", route: "node.internal-dns", icon: "network", group: "Networking", navigate: true})
	}
	if href := clusterHref("node-cluster.nodes", ""); href != "" {
		items = append(items, nodeMenuItem{key: "proxy", label: "Proxy", href: href, icon: "network", group: "Networking", navigate: true})
	}
	items = append(items, nodeMenuItem{key: "security", label: "Security", icon: "shield-alert", group: "Security", disabled: true, navigate: true})
	if c.App.Serves("node.sentinel") {
		warning := !node.IsReachable || !node.IsUsable
		items = append(items, nodeMenuItem{key: "sentinel", label: "Sentinel", route: "node.sentinel", icon: "shield-star", group: "Platform",
			warning: warning, upgrade: admin && !warning && needsUpgrade, navigate: true})
	}
	if c.App.Serves("node.workloads") {
		items = append(items, nodeMenuItem{key: "workloads", label: "Applications", route: "node.workloads", icon: "layers", group: "Platform", navigate: true})
	}
	if c.App.Serves("node.containers") {
		items = append(items, nodeMenuItem{key: "containers", label: "Containers", route: "node.containers", icon: "grid", group: "Platform", navigate: true})
	}
	if c.Team != nil && c.Team.Admin() && c.App.Serves("node.command") {
		items = append(items, nodeMenuItem{key: "terminal", label: "Terminal", route: "node.command", icon: "browser-terminal", group: "Operations", navigate: false})
	}
	items = append(items, nodeMenuItem{key: "images", label: "Images", icon: "layers", group: "Operations", disabled: true, navigate: true})
	items = append(items, nodeMenuItem{key: "docker-cleanup", label: "Docker Cleanup", href: nodePath("node.show") + "#node-image-cleanup-section", icon: "broom", group: "Operations", navigate: true})
	if href := clusterHref("node-cluster.advanced", "#node-cluster-image-storage-section"); href != "" {
		items = append(items, nodeMenuItem{key: "registries", label: "Registries", href: href, icon: "layers", group: "Operations", navigate: true})
	}
	items = append(items, nodeMenuItem{key: "log-drains", label: "Log Drains", icon: "notifications", group: "Operations", disabled: true, navigate: true})
	if c.App.Serves("node.metrics") {
		items = append(items, nodeMenuItem{key: "metrics", label: "Metrics", route: "node.metrics", icon: "graph", group: "Operations", navigate: true})
	}
	items = append(items, nodeMenuItem{key: "analytics", label: "Analytics", icon: "analytics", group: "Operations", disabled: true, navigate: true})
	if c.App.Serves("node.activity") {
		items = append(items, nodeMenuItem{key: "activity", label: "Activity", route: "node.activity", icon: "time-back", group: "Operations", navigate: true})
	}
	if admin && c.App.Serves("node.logs") {
		items = append(items, nodeMenuItem{key: "logs", label: "Logs", route: "node.logs", icon: "file-content", group: "Operations", navigate: true})
	}
	if admin && c.App.Serves("node.danger") {
		items = append(items, nodeMenuItem{key: "danger", label: "Danger Zone", route: "node.danger", icon: "danger", group: "Danger Zone", navigate: true})
	}
	groups, search := []inertia.Props{}, []inertia.Props{}
	index := map[string]int{}
	for _, item := range items {
		if item.route != "" {
			item.href = nodePath(item.route)
		}
		var route, href any
		if item.route != "" {
			route = item.route
		}
		if item.href != "" {
			href = item.href
		}
		row := inertia.P("key", item.key, "label", item.label, "icon", item.icon, "route", route, "href", href,
			"disabled", item.disabled, "navigate", item.navigate, "warning", item.warning, "upgrade", item.upgrade)
		at, known := index[item.group]
		if !known {
			at = len(groups)
			index[item.group] = at
			groups = append(groups, inertia.P("group", item.group, "items", []inertia.Props{}))
		}
		groups[at] = groups[at].With("items", append(groups[at].Get("items").([]inertia.Props), row))
		if item.route != "" && !item.disabled {
			search = append(search, inertia.P("label", item.label, "breadcrumb", item.group, "search_text", item.label+" "+item.group,
				"href", c.URL(item.href), "navigate", item.navigate))
		}
	}
	return groups, search
}
