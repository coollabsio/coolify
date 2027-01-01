// Package clusterapplications has the API routes of the applications, the databases and the stacks that run on the servers of a cluster.
// Their routes have the same handlers where they do the same.
package clusterapplications

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/models"
)

const (
	// isApplication leaves out databases, the services of a stack and preview deployments.
	isApplication = "database_type IS NULL AND node_stack_id IS NULL AND preview_of_id IS NULL"
	isDatabase    = "database_type IS NOT NULL AND node_stack_id IS NULL AND preview_of_id IS NULL"
)

// kind is what the routes below one path are for.
type kind struct{ condition, label string }

func kindOf(c *apiwrite.Call) kind {
	if strings.HasPrefix(c.R.URL.Path, "/api/v1/cluster-databases") {
		return kind{isDatabase, "Cluster database"}
	}
	return kind{isApplication, "Cluster application"}
}

// Index lists the cluster applications or databases that the token can see.
func Index(c *apiwrite.Call) (*apiwrite.Response, error) {
	workloads, err := models.ListOwned[models.NodeWorkload](c.Ctx, c.P.TeamID, "name, id", kindOf(c).condition)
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

// Show gives one cluster application or database.
func Show(c *apiwrite.Call) (*apiwrite.Response, error) {
	workload, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	list, err := present(c, []*models.NodeWorkload{workload})
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, list[0])
}

// find loads the application or the database of the path, see findIn. For a stack it is the service with the name in the field service.
func find(c *apiwrite.Call, level string) (*models.NodeWorkload, error) {
	if isStack(c) {
		return findService(c, level)
	}
	return findIn(c, level, kindOf(c))
}

// findAny also finds the services of a stack and preview deployments by their own UUID.
func findAny(c *apiwrite.Call, level string) (*models.NodeWorkload, error) {
	return findIn(c, level, kind{"true", kindOf(c).label})
}

// findIn loads the workload of the path. One that the caller cannot see does not exist for them. One that they can only see gives a 403.
func findIn(c *apiwrite.Call, level string, kind kind) (*models.NodeWorkload, error) {
	errNotFound := apiwrite.NotFound(kind.label)
	workload, err := models.FirstOwned[models.NodeWorkload](c.Ctx, c.P.TeamID, "", "uuid=$2 AND "+kind.condition, c.Param("uuid"))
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
