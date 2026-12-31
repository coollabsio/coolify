package notify

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/models"
)

func init() {
	class(`Node\ClusterNetworkRecovered`, clusterNetworkRecovered)
	class(`Node\ClusterNetworkUnhealthy`, clusterNetworkUnhealthy)
	class(`Node\Reachable`, nodeReachable)
	class(`Node\Unreachable`, nodeUnreachable)
}

// health is a change of the state of a cluster server or of the network of a cluster.
type health struct {
	good           bool
	title, subject string
	text, details  string
	kind, name     string // The kind is "server" or "cluster".
	url            string
	webhook        *apiwrite.Map
}

func (h health) notification() *Notification {
	event, color, icon, level := "server_unreachable", DiscordError, ":cross_mark:", "error"
	if h.good {
		event, color, icon, level = "server_reachable", DiscordSuccess, ":white_check_mark:", "success"
	}
	plain, html := h.text, h.text
	if h.details != "" {
		plain, html = h.text+"\n"+h.details, h.text+"<br/>"+h.details
	}
	n := &Notification{event: event, thread: event}
	n.alert(color, icon+" "+h.title, h.text, h.title, plain+"\n"+h.url)
	if servers, ok := strings.CutPrefix(h.details, affectedServers); ok {
		n.field("Affected servers", servers)
	}
	n.field(strings.ToUpper(h.kind[:1])+h.kind[1:], "["+h.name+"]("+h.url+")")
	n.cards(h.title, level, html, plain, link("Open "+h.kind, h.url))
	n.telegram = "Coolify: " + plain
	n.mail = email("Coolify: "+h.subject, "node-health-changed", "description", h.text, "details", h.details, "url", h.url)
	n.webhook = h.webhook
	return n
}

const affectedServers = "Affected servers: "

func nodeReachable(b *builder) *Notification {
	node := arg[models.Node](b, "node")
	const title = "Cluster server reachable again"
	url := b.base + "/cluster-server/" + node.UUID
	return health{good: true, title: title, subject: "Cluster server (" + node.Name + ") is reachable again.",
		text: "Cluster server '" + node.Name + "' is connected to Coolify again.", kind: "server", name: node.Name, url: url,
		webhook: apiwrite.M("success", true, "message", title, "event", "server_reachable", "server_name", node.Name, "server_uuid", node.UUID, "server_type", "cluster", "url", url),
	}.notification()
}

func nodeUnreachable(b *builder) *Notification {
	node := arg[models.Node](b, "node")
	workloads, err := models.List[models.NodeWorkload](b.Ctx, "name, id", "id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$1)", node.ID)
	check(err)
	names, affected := []string{}, []any{}
	for _, w := range workloads {
		names, affected = append(names, w.Name), append(affected, apiwrite.M("name", w.Name, "uuid", w.UUID))
	}
	text := "Cluster server '" + node.Name + "' has not been connected to Coolify for more than a minute. Check that the machine and the Sentinel service are running."
	if shown := names[:min(10, len(names))]; len(shown) > 0 {
		text += " Affected applications: " + strings.Join(shown, ", ")
		if more := len(names) - len(shown); more > 0 {
			text += sprint(" and %d more", more)
		}
		text += ". Coolify does not move them automatically."
	}
	cluster := b.withoutIngress(node)
	if cluster != nil {
		text += " It was the last online ingress server of cluster '" + cluster.Name + "', so the domains of the cluster are down. " +
			"To fix it, open the cluster, and under Servers select Turn on ingress for another server and Turn off ingress for '" + node.Name + "'. " +
			"Then point your DNS records to the new ingress server."
	}
	const title = "Cluster server unreachable"
	url := b.base + "/cluster-server/" + node.UUID
	return health{title: title, subject: "Cluster server (" + node.Name + ") is unreachable.", text: text, kind: "server", name: node.Name, url: url,
		webhook: apiwrite.M("success", false, "message", title, "event", "server_unreachable", "server_name", node.Name, "server_uuid", node.UUID, "server_type", "cluster", "url", url,
			"affected_applications", affected, "ingress_down", cluster != nil),
	}.notification()
}

// withoutIngress gives the cluster of an offline ingress server when no other ingress server is online.
func (b *builder) withoutIngress(node *models.Node) *models.NodeCluster {
	if !node.IsIngress || node.NodeClusterID == nil {
		return nil
	}
	others, err := models.List[models.Node](b.Ctx, "id", "node_cluster_id=$1 AND is_ingress AND id<>$2", *node.NodeClusterID, node.ID)
	check(err)
	if slices.ContainsFunc(others, func(other *models.Node) bool { return other.IsUsable && other.IsReachable }) {
		return nil
	}
	cluster, err := models.First[models.NodeCluster](b.Ctx, "", "id=$1", *node.NodeClusterID)
	check(err)
	return cluster
}

func clusterNetworkUnhealthy(b *builder) *Notification {
	cluster, status := arg[models.NodeCluster](b, "cluster"), b.text("networkStatus")
	names := []string{}
	b.read("affectedNodeNames", &names)
	label, details := "failed", ""
	if status == "degraded" {
		label = status
	}
	if len(names) > 0 {
		details = affectedServers + strings.Join(names, ", ")
	}
	title, url := "Cluster network "+label, b.base+"/cluster/"+cluster.UUID
	return health{title: title, subject: "Cluster network (" + cluster.Name + ") is " + label + ".",
		text:    "The private network of cluster '" + cluster.Name + "' is " + label + ". Applications on its servers may not reach each other.",
		details: details, kind: "cluster", name: cluster.Name, url: url,
		webhook: apiwrite.M("success", false, "message", title, "event", "cluster_network_unhealthy", "cluster_name", cluster.Name, "cluster_uuid", cluster.UUID,
			"network_status", status, "affected_servers", names, "url", url),
	}.notification()
}

func clusterNetworkRecovered(b *builder) *Notification {
	cluster := arg[models.NodeCluster](b, "cluster")
	const title = "Cluster network recovered"
	url := b.base + "/cluster/" + cluster.UUID
	return health{good: true, title: title, subject: "Cluster network (" + cluster.Name + ") recovered.",
		text: "The private network of cluster '" + cluster.Name + "' is active again.", kind: "cluster", name: cluster.Name, url: url,
		webhook: apiwrite.M("success", true, "message", title, "event", "cluster_network_recovered", "cluster_name", cluster.Name, "cluster_uuid", cluster.UUID, "url", url),
	}.notification()
}
