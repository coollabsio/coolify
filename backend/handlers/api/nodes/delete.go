package nodes

import (
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodeadmin"
	"app/models"
)

// DeleteNode is ClustersController::destroyNode(): DELETE /nodes/{uuid}.
func DeleteNode(c *apiwrite.Call) (*apiwrite.Response, error) {
	node, err := models.FirstOwned[models.Node](c.Ctx, c.P.TeamID, "", "uuid=$2", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if node == nil || !clusternode.View(c.P) {
		return nil, apiwrite.FailMessage(404, "Node not found.")
	}
	if !c.P.Admin {
		return nil, apiwrite.Denied("")
	}
	force := slices.Contains([]string{"1", "true", "on", "yes"}, strings.ToLower(c.R.URL.Query().Get("force")))
	data, err := nodeadmin.DataOn(c.Ctx, node)
	if err != nil {
		return nil, err
	}
	workloads, err := models.Exists[models.NodeWorkload](c.Ctx, "id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$1)", node.ID)
	if err != nil {
		return nil, err
	}
	if !force && node.NodeClusterID == nil && !workloads && data.Volumes+data.Copies > 0 {
		return nil, apiwrite.Fail(400, apiwrite.M("message", nodeadmin.DataError(data.Volumes, data.Copies), "volumes", data.Volumes, "volume_copies", data.Copies))
	}
	if err := nodeadmin.Delete(c.Unit, node.ID, force, "api"); err != nil {
		if refusal, ok := errors.AsType[nodeadmin.Refusal](err); ok {
			return nil, apiwrite.FailMessage(400, string(refusal))
		}
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Node deleted."))
}
