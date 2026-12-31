package web

import (
	"app/handlers/web/clusters"
	"app/internal/webauth"
)

// webClusterRoutes are the pages and the actions of a cluster.
func webClusterRoutes(app *webauth.App) {
	app.Handle("node-cluster.show", clusters.Show)
	app.Handle("node-cluster.resources", clusters.Show)
	app.Handle("node-cluster.nodes", clusters.Show)
	app.Handle("node-cluster.firewall", clusters.Show)
	app.Handle("node-cluster.advanced", clusters.Show)
	app.Handle("node-cluster.delete", clusters.Show)

	app.Handle("node-cluster.actions.settings", clusters.SaveSettings)
	app.Handle("node-cluster.actions.pressure-policy", clusters.SavePressurePolicy)
	app.Handle("node-cluster.actions.failover", clusters.SaveFailover)
	app.Handle("node-cluster.actions.image-storage", clusters.SaveImageStorage)
	app.Handle("node-cluster.actions.network.reconcile", clusters.ReconcileNetwork)
	app.HandleSlow("node-cluster.actions.network.repair", clusters.RepairNetwork)
	app.Handle("node-cluster.actions.sentinel.upgrade", clusters.UpgradeSentinel)
	app.Handle("node-cluster.actions.ingress-tls-key.rotate", clusters.RotateIngressTLSKey)
	app.Handle("node-cluster.actions.servers.assign", clusters.AssignNode)
	app.Handle("node-cluster.actions.servers.ingress", clusters.SetIngress)
	app.Handle("node-cluster.actions.servers.builder", clusters.SetBuilder)
	app.Handle("node-cluster.actions.servers.tls-issuer", clusters.MakeTLSIssuer)
	app.Handle("node-cluster.actions.firewall-rules.add", clusters.AddFirewallRule)
	app.Handle("node-cluster.actions.firewall-rules.canvas", clusters.CreateFirewallRule)
	app.Handle("node-cluster.actions.firewall-rules.remove", clusters.RemoveFirewallRule)
	app.HandleSlow("node-cluster.actions.destroy", clusters.Destroy)
	app.Handle("server.clusters.store", clusters.StoreServerCluster)
}
