// Package clusters serves the pages of a cluster and their actions.
package clusters

import (
	"app/internal/clusteradmin"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodelink"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

const actionsSuffix = "/actions"

type pageInfo struct {
	component string
	title     string
}

var pages = map[string]pageInfo{
	"node-cluster.show":      {"Cluster/General", "General"},
	"node-cluster.resources": {"Cluster/Resources", "Resources"},
	"node-cluster.nodes":     {"Cluster/Servers", "Servers"},
	"node-cluster.firewall":  {"Cluster/Firewall", "Firewall"},
	"node-cluster.advanced":  {"Cluster/Advanced", "Advanced"},
	"node-cluster.delete":    {"Cluster/Danger", "Danger Zone"},
}

func requireInUse(c *webauth.Context) error {
	used, err := nodelink.InUse(c)
	if err == nil && !used {
		err = webauth.NotFound
	}
	return err
}

func requireEnabled(c *webauth.Context) error {
	enabled, err := clusternode.Enabled(c)
	if err == nil && !enabled {
		err = webauth.NotFound
	}
	return err
}

func isVisit(c *webauth.Context) bool {
	return c.R.Method == "GET" && c.R.Header.Get("X-Inertia-Partial-Component") == "" && !c.ExpectsJSON()
}

// find loads the cluster of the session team for a page visit, and of any team of the user for a poll or an action.
// It checks the view policy of the cluster.
func find(c *webauth.Context, uuid string, visit bool) (*models.NodeCluster, error) {
	teams := []int64{}
	if visit {
		if c.Team != nil {
			teams = append(teams, c.Team.ID)
		}
	} else {
		for _, team := range c.User.OpenTeams() {
			teams = append(teams, team.ID)
		}
	}
	list, err := models.List[models.NodeCluster](c, "id", "uuid=$1 AND team_id=ANY($2)", uuid, teams)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, webauth.Missing("NodeCluster")
	}
	access, err := c.AccessTo(list[0].TeamID)
	if err != nil {
		return nil, err
	}
	if !clusternode.View(access) {
		return nil, webauth.Forbidden
	}
	return list[0], nil
}

func admin(c *webauth.Context, team int64) bool {
	member := c.User.TeamByID(team)
	return member != nil && member.Admin()
}

func clusterLayout(c *webauth.Context, cluster *models.NodeCluster) (inertia.Props, error) {
	hasStatus, err := models.ExistsOwned[models.Node](c, cluster.TeamID, "node_cluster_id=$2", cluster.ID)
	if err != nil {
		return nil, err
	}
	warning, err := clusteradmin.HasNodesNeedingAttention(c, cluster)
	if err != nil {
		return nil, err
	}
	type item struct {
		key, label, route, icon, group string
		warning                        bool
		visible                        bool
	}
	items := []item{
		{"general", "General", "node-cluster.show", "settings", "Settings", false, true},
		{"advanced", "Advanced", "node-cluster.advanced", "grid", "Settings", false, true},
		{"resources", "Resources", "node-cluster.resources", "layers", "Cluster", false, true},
		{"nodes", "Servers", "node-cluster.nodes", "servers", "Network", warning, true},
		{"firewall", "Firewall", "node-cluster.firewall", "shield-star", "Network", false, true},
		{"danger", "Danger Zone", "node-cluster.delete", "danger", "Danger Zone", false, admin(c, cluster.TeamID)},
	}
	groups, search := []inertia.Props{}, []inertia.Props{}
	index := map[string]int{}
	for _, entry := range items {
		if !entry.visible {
			continue
		}
		href := c.Path(entry.route, "cluster_uuid", cluster.UUID)
		row := inertia.P("key", entry.key, "label", entry.label, "icon", entry.icon, "route", entry.route, "href", href,
			"disabled", false, "navigate", true, "warning", entry.warning, "upgrade", false)
		at, known := index[entry.group]
		if !known {
			at = len(groups)
			index[entry.group] = at
			groups = append(groups, inertia.P("group", entry.group, "items", []inertia.Props{}))
		}
		groups[at] = groups[at].With("items", append(groups[at].Get("items").([]inertia.Props), row))
		search = append(search, inertia.P("label", entry.label, "breadcrumb", entry.group, "search_text", entry.label+" "+entry.group,
			"href", c.URL(href), "navigate", true))
	}
	label, kind := nodenetwork.Badge(cluster)
	showsBadge := kind != "success" && hasStatus
	return inertia.P(
		"clusterLayout", inertia.P("uuid", cluster.UUID, "name", cluster.Name, "menu", groups, "searchItems", search,
			"network", inertia.P("hasStatus", hasStatus, "showsBadge", showsBadge, "label", label, "type", kind,
				"isReconciling", cluster.NetworkStatus == nodenetwork.Reconciling)),
		"navContext", []inertia.Props{inertia.P("depth", 0, "label", "Servers", "backTitle", "Back to the main menu", "name", nil)},
	), nil
}

// Show is the handler of every cluster page.
func Show(c *webauth.Context) (*webauth.Response, error) {
	if err := requireInUse(c); err != nil {
		return nil, err
	}
	route := c.Route.Name
	info, ok := pages[route]
	if !ok {
		return nil, webauth.NotFound
	}
	cluster, err := find(c, c.Params["cluster_uuid"], isVisit(c))
	if err != nil {
		return nil, err
	}
	layout, err := clusterLayout(c, cluster)
	if err != nil {
		return nil, err
	}
	canUpdate := admin(c, cluster.TeamID)
	now := c.App.Now()
	props := inertia.P("title", phpvalue.Shorten(cluster.Name, 24)+" > "+info.title+" | Cluster | Coolify")
	props = append(props, layout...)
	props = append(props, inertia.P(
		"canUpdate", canUpdate,
		"actionUrl", c.Path("node-cluster.show", "cluster_uuid", cluster.UUID)+actionsSuffix,
	)...)
	props = append(props,
		inertia.Prop{Name: "form", Value: inertia.Lazy(func() (any, error) { return formValues(c, cluster) })},
		inertia.Prop{Name: "data", Value: inertia.Lazy(func() (any, error) {
			switch route {
			case "node-cluster.show":
				return generalData(c, cluster, now)
			case "node-cluster.resources":
				return resourcesData(c, cluster, c.Query("search"), now)
			case "node-cluster.nodes":
				return serversData(c, cluster, canUpdate, admin(c, c.Team.ID), now)
			case "node-cluster.firewall":
				return firewallData(c, cluster)
			case "node-cluster.advanced":
				return advancedData(c, cluster, canUpdate, now)
			default:
				return inertia.P("canDelete", canUpdate), nil
			}
		})},
	)
	return c.Render(info.component, props)
}
