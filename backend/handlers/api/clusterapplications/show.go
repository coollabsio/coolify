// Package clusterapplications has the API routes of the applications that run on the servers of a cluster.
package clusterapplications

import (
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/models"
)

// isApplication leaves out databases, the services of a stack and preview deployments.
const isApplication = "database_type IS NULL AND node_stack_id IS NULL AND preview_of_id IS NULL"

var errNotFound = apiwrite.NotFound("Cluster application")

// Index lists the cluster applications that the token can see.
func Index(c *apiwrite.Call) (*apiwrite.Response, error) {
	workloads, err := models.ListOwned[models.NodeWorkload](c.Ctx, c.P.TeamID, "name, id", isApplication)
	if err != nil {
		return nil, err
	}
	visible := []*models.NodeWorkload{}
	for _, workload := range workloads {
		allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Read, workload.ID)
		if err != nil {
			return nil, err
		}
		if allowed {
			visible = append(visible, workload)
		}
	}
	list, err := present(c, visible)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, list)
}

// Show gives one cluster application.
func Show(c *apiwrite.Call) (*apiwrite.Response, error) {
	workload, err := find(c, clusternode.Read, isApplication)
	if err != nil {
		return nil, err
	}
	list, err := present(c, []*models.NodeWorkload{workload})
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, list[0])
}

// find loads the workload of the path. One that the caller cannot see does not exist for them. One that they can only see gives a 403.
func find(c *apiwrite.Call, level, kind string) (*models.NodeWorkload, error) {
	workload, err := models.FirstOwned[models.NodeWorkload](c.Ctx, c.P.TeamID, "", "uuid=$2 AND "+kind, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if workload == nil {
		return nil, errNotFound
	}
	if visible, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Read, workload.ID); err != nil {
		return nil, err
	} else if !visible {
		return nil, errNotFound
	}
	if allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, level, workload.ID); err != nil {
		return nil, err
	} else if !allowed {
		return nil, apiwrite.Denied("")
	}
	return workload, nil
}
