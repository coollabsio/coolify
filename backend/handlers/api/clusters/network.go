package clusters

import (
	"net/http"

	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/models"
)

// ReconcileNetwork is POST /clusters/{uuid}/network/reconcile.
func ReconcileNetwork(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := findCluster(c)
	if err != nil {
		return nil, err
	}
	if err := authorizeUpdate(c); err != nil {
		return nil, err
	}
	queued, err := clusteradmin.ReconcileNetwork(c.Unit, cluster)
	if err != nil {
		return nil, answer(err)
	}
	if !queued {
		return nil, apiwrite.FailMessage(http.StatusBadRequest, "Cluster network reconciliation is already running.")
	}
	if err := c.Audit("api.cluster.network_reconcile", apiwrite.M("team_id", cluster.TeamID, "cluster_uuid", cluster.UUID)); err != nil {
		return nil, err
	}
	reloaded, err := models.First[models.NodeCluster](c.Ctx, "", "id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	status := ""
	if reloaded != nil {
		status = reloaded.NetworkStatus
	}
	return apiwrite.JSON(http.StatusOK, apiwrite.M("message", "Cluster network reconciliation queued.", "network_status", status))
}

// RepairNetwork is POST /clusters/{uuid}/network/repair.
func RepairNetwork(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := findCluster(c)
	if err != nil {
		return nil, err
	}
	if err := authorizeUpdate(c); err != nil {
		return nil, err
	}
	if err := waiting(c); err != nil {
		return nil, err
	}
	if err := clusteradmin.RepairNetwork(c.Ctx, c.Acting(), cluster); err != nil {
		return nil, answer(err)
	}
	if err := c.Audit("api.cluster.network_repair", apiwrite.M("team_id", cluster.TeamID, "cluster_uuid", cluster.UUID)); err != nil {
		return nil, err
	}
	reloaded, err := models.First[models.NodeCluster](c.Ctx, "", "id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	status := ""
	if reloaded != nil {
		status = reloaded.NetworkStatus
	}
	return apiwrite.JSON(http.StatusOK, apiwrite.M("message", "Cluster network state restored over SSH. Reconcile the network to verify current state.", "network_status", status))
}

// UpgradeSentinel is POST /clusters/{uuid}/sentinel/upgrade.
func UpgradeSentinel(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := findCluster(c)
	if err != nil {
		return nil, err
	}
	if err := authorizeUpdate(c); err != nil {
		return nil, err
	}
	nodes, err := clusteradmin.UpgradeSentinel(c.Unit, cluster, c.P.UserID)
	if err != nil {
		return nil, answer(err)
	}
	if len(nodes) == 0 {
		return nil, apiwrite.FailMessage(http.StatusBadRequest, "Sentinel is up to date on every server of this cluster.")
	}
	if err := c.Audit("api.cluster.sentinel_upgrade", apiwrite.M("team_id", cluster.TeamID, "cluster_uuid", cluster.UUID)); err != nil {
		return nil, err
	}
	uuids := make([]any, len(nodes))
	for i, node := range nodes {
		uuids[i] = node.UUID
	}
	return apiwrite.JSON(http.StatusOK, apiwrite.M("message", "Sentinel upgrade queued. Servers are upgraded one at a time.", "server_uuids", uuids))
}
