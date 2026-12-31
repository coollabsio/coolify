package clusternode

import (
	"context"

	"app/models"
)

// WithoutCapability has the names of the servers in the clusters of a workload whose Sentinel does not report a capability.
func WithoutCapability(ctx context.Context, workload int64, capability string) ([]string, error) {
	nodes, err := models.List[models.Node](ctx, "name,id", `node_cluster_id IN (SELECT n.node_cluster_id FROM node_workload_nodes p
 JOIN nodes n ON n.id=p.node_id WHERE p.node_workload_id=$1)`, workload)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, node := range nodes {
		if supported, _ := Supports(node, capability); !supported {
			names = append(names, node.Name)
		}
	}
	return names, nil
}
