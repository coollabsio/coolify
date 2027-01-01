package nodes

import (
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodenetwork"
	"app/models"
)

// Roles turns the ingress of a server on or off.
func Roles(c *apiwrite.Call) (*apiwrite.Response, error) {
	node, err := models.FirstOwned[models.Node](c.Ctx, c.P.TeamID, "", "uuid=$2", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if node == nil || node.NodeClusterID == nil || !clusternode.View(c.P) {
		return nil, apiwrite.NotFound("Node")
	}
	if !c.P.Admin {
		return nil, apiwrite.Denied("")
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("is_ingress", "sometimes|boolean"), apiwrite.F("is_builder", "sometimes|boolean")).
		Extra(in, "is_ingress", "is_builder"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if in.Has("is_builder") && in.Boolean("is_builder", false) != node.IsBuilder {
		return nil, apiwrite.InvalidField("is_builder", "Coolify cannot change the builder role yet.")
	}
	if in.Has("is_ingress") {
		cluster, err := models.Find[models.NodeCluster](c.Ctx, *node.NodeClusterID)
		if err != nil {
			return nil, err
		}
		if cluster == nil {
			return nil, apiwrite.NotFound("Node")
		}
		if err := nodenetwork.SetIngress(c.Unit, cluster, node.ID, in.Boolean("is_ingress", false)); err != nil {
			return nil, err
		}
		if err := models.Refresh(c.Ctx, node); err != nil {
			return nil, err
		}
	}
	clusters, err := models.ListOwned[models.NodeCluster](c.Ctx, c.P.TeamID, "id", "id=$2", node.NodeClusterID)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, nodeFields(node, clusters))
}
