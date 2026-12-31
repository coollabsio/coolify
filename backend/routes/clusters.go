package routes

import (
	"app/handlers/api/clusters"
	"app/handlers/api/nodes"
	"app/internal/api"
)

// clusterRoutes read through a unit, because the status of an application needs one.
func clusterRoutes(r *api.Router) {
	r.Write("GET /clusters", nodes.InUse(nodes.Clusters))
	r.Write("GET /clusters/{uuid}", nodes.InUse(nodes.ShowCluster))
	r.Write("POST /clusters", nodes.Enabled(clusters.Store))
	r.Write("PATCH /clusters/{uuid}", nodes.InUse(clusters.Update))
	r.Write("DELETE /clusters/{uuid}", nodes.InUse(clusters.Destroy))
	r.Write("POST /clusters/{uuid}/servers", nodes.Enabled(clusters.AddServer))
	r.Write("DELETE /clusters/{uuid}/servers/{server_uuid}", nodes.InUse(clusters.RemoveServer))
	r.Write("GET /clusters/{uuid}/firewall-rules", nodes.InUse(clusters.FirewallRules))
	r.Write("POST /clusters/{uuid}/firewall-rules", nodes.Enabled(clusters.AddFirewallRule))
	r.Write("DELETE /clusters/{uuid}/firewall-rules/{rule_uuid}", nodes.InUse(clusters.RemoveFirewallRule))
	r.Write("POST /clusters/{uuid}/network/reconcile", nodes.InUse(clusters.ReconcileNetwork))
	r.Write("POST /clusters/{uuid}/network/repair", nodes.InUse(clusters.RepairNetwork))
	r.Write("POST /clusters/{uuid}/sentinel/upgrade", nodes.InUse(clusters.UpgradeSentinel))
}
