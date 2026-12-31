package nodes

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodeadmin"
	"app/models"
)

// Builds is ClustersController::builds(): PATCH /nodes/{uuid}/builds.
func Builds(c *apiwrite.Call) (*apiwrite.Response, error) {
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
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("concurrent_builds", "integer"),
		apiwrite.F("memory_limit_gb", "nullable|numeric"),
		apiwrite.F("cpu_limit", "nullable|numeric"),
		apiwrite.F("cache_gb", "nullable|integer"),
	).Extra(in, "concurrent_builds", "memory_limit_gb", "cpu_limit", "cache_gb"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	updated, _, errs, err := nodeadmin.SetBuildLimits(c.Unit, node, in)
	if err != nil {
		if refusal, ok := errors.AsType[nodeadmin.Refusal](err); ok {
			return nil, apiwrite.FailMessage(400, string(refusal))
		}
		return nil, err
	}
	if errs != nil && errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	clusters, err := models.ListOwned[models.NodeCluster](c.Ctx, c.P.TeamID, "id", "id=$2", updated.NodeClusterID)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, nodeFields(updated, clusters))
}
