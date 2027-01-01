package dashboard

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodeadmin"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

const mapServers = 8

// clusterMap is the infrastructure map: the clusters of the team with their servers, applications, firewall rules and public domains, and
// the Docker servers. It is nil when the page has no map.
func clusterMap(c *webauth.Context, access *webauth.Access, fleet []*fleetServer) (any, error) {
	enabled, err := clusternode.Enabled(c)
	if err != nil || !enabled || !access.WholeTeam() {
		return nil, err
	}
	clusters, err := models.ListOwned[models.NodeCluster](c, c.Team.ID, "name", "true")
	// An open map that lost its last cluster still gets its Docker servers.
	if err != nil || len(clusters) == 0 && c.R.Header.Get("X-Inertia-Partial-Data") == "" {
		return nil, err
	}
	list := []inertia.Props{}
	for _, cluster := range clusters {
		data, err := mapCluster(c, cluster)
		if err != nil {
			return nil, err
		}
		list = append(list, data)
	}
	env, err := environmentOf(c)
	if err != nil {
		return nil, err
	}
	fleet = slices.Clone(fleet)
	slices.SortStableFunc(fleet, func(a, b *fleetServer) int { return phpvalue.CompareNatural(a.Name, b.Name) })
	servers := []inertia.Props{}
	for _, server := range fleet[:min(mapServers, len(fleet))] {
		label, kind := server.status(env)
		servers = append(servers, inertia.P("uuid", server.UUID, "name", server.Name, "href", c.Path("server.show", "server_uuid", server.UUID), "status", label, "statusType", kind))
	}
	return inertia.P("clusters", list, "dockerServers", servers, "dockerServersTotal", len(fleet), "serversHref", c.Path("server.index")), nil
}

func mapCluster(c *webauth.Context, cluster *models.NodeCluster) (inertia.Props, error) {
	members, err := clusteradmin.Nodes(c, cluster)
	if err != nil {
		return nil, err
	}
	apps, err := clusteradmin.MeshWorkloads(c, cluster)
	if err != nil {
		return nil, err
	}
	var statuses map[int64]string
	if err := c.Write(func(u *apiwrite.Unit) (err error) {
		statuses, err = workload.Statuses(u, apps...)
		return err
	}); err != nil {
		return nil, err
	}
	pages, err := models.Select[struct {
		Workload    int64  `db:"id"`
		UUID        string `db:"uuid"`
		Environment string `db:"environment"`
		Project     string `db:"project"`
	}](c, `SELECT w.id,w.uuid,e.uuid AS environment,p.uuid AS project FROM node_workloads w JOIN environments e ON e.id=w.environment_id JOIN projects p ON p.id=e.project_id
 WHERE w.team_id=$1 AND p.team_id=$1`, cluster.TeamID)
	if err != nil {
		return nil, err
	}
	links := map[int64]string{}
	for _, page := range pages {
		links[page.Workload] = c.Path("project.cluster-application.show", "project_uuid", page.Project, "environment_uuid", page.Environment, "workload_uuid", page.UUID)
	}
	placed, err := models.Select[struct {
		Workload int64 `db:"node_workload_id"`
		Node     int64 `db:"node_id"`
	}](c, `SELECT DISTINCT p.node_workload_id,p.node_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE n.node_cluster_id=$1`, cluster.ID)
	if err != nil {
		return nil, err
	}
	on := map[[2]int64]bool{}
	for _, placement := range placed {
		on[[2]int64{placement.Node, placement.Workload}] = true
	}
	sources, destinations := map[int64]string{}, map[int64]string{}
	servers, ingress := []inertia.Props{}, []inertia.Props{}
	for _, app := range apps {
		destinations[app.ID] = app.UUID
		ports := clusteradmin.DomainPorts(app)
		if len(ports) == 0 {
			continue
		}
		domains := []string{}
		values, _ := app.Domains.Decode().([]any)
		for _, domain := range values {
			domains = append(domains, apiwrite.String(domain))
		}
		ingress = append(ingress, inertia.P("appUuid", app.UUID, "domains", domains, "ports", ports))
	}
	for _, node := range members {
		sources[node.ID] = node.UUID
		rows := []inertia.Props{}
		for _, app := range apps {
			if !on[[2]int64{node.ID, app.ID}] {
				continue
			}
			var href any
			if link := links[app.ID]; link != "" {
				href = link
			}
			state, _, _ := strings.Cut(statuses[app.ID], ":")
			rows = append(rows, inertia.P("uuid", app.UUID, "name", app.Name, "href", href, "status", apiwrite.Title(state), "statusType", workload.StateBadge(state)))
		}
		label, kind := clusteradmin.NodeStatus(node)
		public, publicKind := ingressBadge(clusteradmin.NodeIngressState(cluster, node))
		servers = append(servers, inertia.P("uuid", node.UUID, "name", node.Name, "href", c.Path("node.show", "node_uuid", node.UUID), "status", label, "statusType", kind,
			"ingress", public, "ingressType", publicKind, "apps", rows))
	}
	rules, err := models.List[models.NodeFirewallRule](c, "id", "node_cluster_id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	lines := []inertia.Props{}
	for _, rule := range rules {
		kind, source := "workload", ""
		if rule.SourceNodeID != nil {
			kind, source = "node", sources[*rule.SourceNodeID]
		} else if rule.SourceWorkloadID != nil {
			source = destinations[*rule.SourceWorkloadID]
		}
		if destination := destinations[rule.DestinationWorkloadID]; source != "" && destination != "" {
			lines = append(lines, inertia.P("uuid", rule.UUID, "sourceType", kind, "sourceUuid", source, "destinationUuid", destination, "protocol", rule.Protocol, "port", rule.Port))
		}
	}
	label, kind := nodenetwork.Badge(cluster)
	return inertia.P("uuid", cluster.UUID, "name", cluster.Name, "href", c.Path("node-cluster.show", "cluster_uuid", cluster.UUID),
		"firewallHref", c.Path("node-cluster.firewall", "cluster_uuid", cluster.UUID), "status", label, "statusType", kind, "servers", servers, "rules", lines, "ingress", ingress), nil
}

func ingressBadge(state string) (label, kind string) {
	switch state {
	case "active":
		return "Active", "success"
	case "pending":
		return "Pending", "warning"
	}
	return "Off", "neutral"
}

// sentinelUpgrades are the servers of the clusters with an older Sentinel. They are no tab of the dashboard.
func (d *dashboardChecks) sentinelUpgrades() ([]attention, error) {
	if !d.c.Team.Admin() {
		return nil, nil
	}
	release, err := nodeadmin.LatestRelease(d.c)
	if err != nil || release == nil {
		return nil, err
	}
	nodes, err := models.ListOwned[models.Node](d.c, d.c.Team.ID, "name", "is_usable")
	var out []attention
	for _, node := range nodes {
		if nodeadmin.NeedsUpgrade(node, release) {
			out = append(out, attention{key: "sentinel-upgrade-" + node.UUID, urgency: 2, badge: "warning", label: "Upgrade available",
				title: "Sentinel " + nodeadmin.Label(release.Version, release.Image) + " is available", subtitle: node.Name,
				url: d.c.Path("node.sentinel", "node_uuid", node.UUID), action: "Upgrade", iconName: "shield-star"})
		}
	}
	return out, err
}
