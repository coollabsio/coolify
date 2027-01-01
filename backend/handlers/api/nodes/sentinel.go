package nodes

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodeadmin"
	"app/models"
)

// UpgradeSentinel is ClustersController::upgradeSentinel(): POST /nodes/{uuid}/sentinel/upgrade.
func UpgradeSentinel(c *apiwrite.Call) (*apiwrite.Response, error) {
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
	operation, err := nodeadmin.Start(c.Unit, node, &c.P.UserID)
	if err != nil {
		if refusal, ok := errors.AsType[nodeadmin.Refusal](err); ok {
			return nil, apiwrite.FailMessage(400, string(refusal))
		}
		return nil, err
	}
	c.Dispatch(nodeadmin.Job(operation.ID))
	return apiwrite.JSON(200, apiwrite.M("message", "Sentinel upgrade queued.", "operation_uuid", operation.UUID))
}
