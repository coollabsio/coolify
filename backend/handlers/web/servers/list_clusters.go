package servers

import (
	"net/url"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodenetwork"
	"app/internal/nodesetup"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// clusterGroups has the clusters of the current team with their servers, and the servers without a cluster.
func clusterGroups(c *webauth.Context, onboards bool) (any, error) {
	clusters, err := models.ListOwned[models.NodeCluster](c, c.Team.ID, "name", "true")
	if err != nil {
		return nil, err
	}
	nodes, err := models.ListOwned[models.Node](c, c.Team.ID, "name", "true")
	if err != nil {
		return nil, err
	}
	members, unassigned := map[int64][]inertia.Props{}, []inertia.Props{}
	byID := map[int64]*models.NodeCluster{}
	for _, cluster := range clusters {
		byID[cluster.ID] = cluster
	}
	for _, node := range nodes {
		if node.NodeClusterID == nil {
			unassigned = append(unassigned, nodeRow(c, node, nil, onboards))
		} else {
			members[*node.NodeClusterID] = append(members[*node.NodeClusterID], nodeRow(c, node, byID[*node.NodeClusterID], onboards))
		}
	}
	reconciling, groups := false, []inertia.Props{}
	for _, cluster := range clusters {
		reconciling = reconciling || cluster.NetworkStatus == nodenetwork.Reconciling
		rows := members[cluster.ID]
		var badge, href any
		if label, kind := nodenetwork.Badge(cluster); kind != "success" && len(rows) > 0 {
			badge = inertia.P("status", label, "type", kind)
		}
		if rows == nil {
			rows = []inertia.Props{}
		}
		if c.App.Serves("node-cluster.show") {
			href = c.Path("node-cluster.show", "cluster_uuid", cluster.UUID)
		}
		groups = append(groups, inertia.P("uuid", cluster.UUID, "name", cluster.Name, "description", cluster.Description, "href", href, "networkBadge", badge, "nodes", rows))
	}
	return inertia.P("reconciling", reconciling, "clusters", groups, "unassigned", unassigned), nil
}

func nodeRow(c *webauth.Context, node *models.Node, cluster *models.NodeCluster, onboards bool) inertia.Props {
	badge := func(status, kind string) inertia.Props { return inertia.P("status", status, "type", kind) }
	status := badge("Ready", "success")
	switch {
	case !node.IsReachable:
		status = badge("Unreachable", "error")
	case !node.IsUsable:
		status = badge("Not ready", "warning")
	}
	ingress := badge("Off", "neutral")
	switch metadata := clusternode.Metadata(node); {
	case !node.IsIngress:
	case cluster == nil:
		ingress = badge("On", "success")
	case metadata.Get("ingress_active") == true && apiwrite.Int(metadata.Get("ingress_applied_revision")) == cluster.DesiredRevision:
		ingress = badge("Active", "success")
	default:
		ingress = badge("Pending", "warning")
	}
	var architecture any
	if name := workload.Architecture(node); name != "" {
		architecture = name
	}
	// Go cannot upgrade Sentinel yet, so the row does not offer it.
	return inertia.P("uuid", node.UUID, "name", node.Name, "description", node.Description, "href", nodeHref(c, node, onboards), "architecture", architecture,
		"ingress", ingress, "sentinelVersion", node.SentinelVersion, "needsSentinelUpgrade", false, "status", status)
}

// nodeHref is the page of the server, or the onboarding while it is not complete and the user can open it.
func nodeHref(c *webauth.Context, node *models.Node, onboards bool) any {
	onboarding := nodesetup.Onboarding(node).Get("status")
	switch {
	case onboarding != nil && onboarding != nodesetup.StatusReady && onboards:
		return c.Path("node.onboarding") + "?server=" + url.QueryEscape(node.UUID)
	case c.App.Serves("node.show"):
		return c.Path("node.show", "node_uuid", node.UUID)
	}
	return nil
}
