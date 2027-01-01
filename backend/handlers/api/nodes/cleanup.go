package nodes

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodeadmin"
	"app/models"
)

// CleanupImages is ClustersController::cleanupImages(): POST /nodes/{uuid}/image-cleanup.
func CleanupImages(c *apiwrite.Call) (*apiwrite.Response, error) {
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
	operation, created, err := nodeadmin.QueueImageCleanup(c.Unit, node, &c.P.UserID, "manual")
	if err != nil {
		if refusal, ok := errors.AsType[nodeadmin.Refusal](err); ok {
			return nil, apiwrite.FailMessage(400, string(refusal))
		}
		return nil, err
	}
	if created {
		c.Dispatch(nodeadmin.ImageCleanupJob(operation.ID))
	}
	message := "An image cleanup is already queued or running."
	if created {
		message = "Image cleanup queued."
	}
	return apiwrite.JSON(200, apiwrite.M("message", message, "operation_uuid", operation.UUID))
}
