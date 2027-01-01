package mcp

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/nodestack"
	"app/internal/workload"
	"app/models"
)

// nodesInUse tells whether this instance has Nodes or can add them. The routes of clusters and cluster applications
// answer 404 while Nodes are off in Settings > Advanced and no Node exists.
func (c *call) nodesInUse() bool {
	inUse, err := nodelink.InUse(c.s.Write.Context(c.ctx))
	if err != nil {
		c.s.report(err)
	}
	return inUse
}

// clusterTables are the resources of clusters in the inventory of list_resources. A preview and a service of a stack are parts of another
// resource.
var clusterTables = map[string]string{
	"node_workload":             "node_workloads WHERE preview_of_id IS NULL AND node_stack_id IS NULL",
	"node_workload_application": "node_workloads WHERE preview_of_id IS NULL AND node_stack_id IS NULL AND database_type IS NULL",
	"node_workload_database":    "node_workloads WHERE preview_of_id IS NULL AND node_stack_id IS NULL AND database_type IS NOT NULL",
	"node_stack":                "(SELECT *,NULL::text AS description,NULL::text AS database_type FROM node_stacks) s",
}

// clusterModel is the name of the record, which the filter of the tags uses.
func clusterModel(key string) string {
	if strings.HasPrefix(key, "node_workload") {
		return "node_workload"
	}
	return key
}

// clusterModels are the keys of clusterTables for the type filter. A stack lists its services, like a service.
func (c *call) clusterModels(kind string) ([]string, error) {
	enabled, err := clusternode.Enabled(c.s.Write.Context(c.ctx))
	if err != nil || !enabled {
		return nil, err
	}
	switch kind {
	case "application":
		return []string{"node_workload_application"}, nil
	case "database":
		return []string{"node_workload_database"}, nil
	case "service":
		return []string{"node_stack"}, nil
	}
	return []string{"node_workload", "node_stack"}, nil
}

// clusterStatuses sets the status of the cluster resources, which comes from their containers.
func (c *call) clusterStatuses(rows []row) error {
	var workloads, stacks []int64
	for _, r := range rows {
		if r.model == "node_stack" {
			stacks = append(stacks, r.id)
		} else if r.kind == "cluster" {
			workloads = append(workloads, r.id)
		}
	}
	if len(workloads)+len(stacks) == 0 {
		return nil
	}
	return c.s.Write.InTx(c.ctx, func(u *apiwrite.Unit) error {
		list, err := models.ListOwned[models.NodeWorkload](u.Ctx, c.p.TeamID, "id", "id=ANY($2)", workloads)
		if err != nil {
			return err
		}
		ofWorkloads, err := workload.Statuses(u, list...)
		if err != nil {
			return err
		}
		ofStacks, err := nodestack.Statuses(u, stacks...)
		if err != nil {
			return err
		}
		for i, r := range rows {
			if r.kind != "cluster" {
				continue
			}
			status := ofWorkloads[r.id]
			if r.model == "node_stack" {
				status = ofStacks[r.id]
			}
			rows[i].status = &status
		}
		return nil
	})
}
