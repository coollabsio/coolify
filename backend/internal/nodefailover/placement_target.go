package nodefailover

import (
	"cmp"
	"context"
	"slices"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodenetwork"
	"app/internal/workload"
	"app/models"
)

// targetForFailover is FailOverNode::target() with the placement rules of CreateClusterDockerImageWorkload::placementNode():
// an allowed workload server of the cluster that takes a deployment, does not run the workload, fits the image and has a
// CPU architecture of the image.
func targetForFailover(ctx context.Context, s *apiwrite.Service, source *models.Node, workloadRow *models.NodeWorkload, revision *models.NodeWorkloadRevision) (*models.Node, error) {
	if source.NodeClusterID == nil {
		return nil, refusal("The cluster has no workload server that can accept a deployment.")
	}
	dbCtx := s.Context(ctx)
	cluster, err := models.First[models.NodeCluster](dbCtx, "", "id=$1", *source.NodeClusterID)
	if err != nil {
		return nil, err
	}
	if cluster == nil {
		return nil, refusal("The cluster has no workload server that can accept a deployment.")
	}
	nodes, err := models.List[models.Node](dbCtx, "id", "node_cluster_id=$1 AND team_id=$2 AND is_usable", cluster.ID, source.TeamID)
	if err != nil {
		return nil, err
	}
	placements, err := workloadPlacements(dbCtx, workloadRow.ID)
	if err != nil {
		return nil, err
	}
	excluded := map[int64]bool{source.ID: true}
	for _, p := range placements {
		excluded[p.NodeID] = true
	}
	selected, err := selectedNodeIDs(dbCtx, workloadRow.ID)
	if err != nil {
		return nil, err
	}
	if len(selected) > 0 {
		for _, node := range nodes {
			if !slices.Contains(selected, node.ID) {
				excluded[node.ID] = true
			}
		}
	}
	now := nowOf(s)
	type scored struct {
		node *models.Node
		free float64
	}
	var available []scored
	for _, node := range nodes {
		if excluded[node.ID] || !runsWorkloadsNode(node) || !nodenetwork.Deployable(cluster, node) {
			continue
		}
		available = append(available, scored{node, freeMemory(node)})
	}
	slices.SortStableFunc(available, func(a, b scored) int {
		if a.free != b.free {
			if a.free > b.free {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.node.ID, b.node.ID)
	})
	var fitting []*models.Node
	for _, item := range available {
		fit, err := architectureFits(dbCtx, item.node, revision)
		if err != nil {
			return nil, err
		}
		if fit {
			fitting = append(fitting, item.node)
		}
	}
	if len(fitting) == 0 && len(available) > 0 {
		return nil, refusal("The cluster has no workload server with a CPU architecture of the image. Coolify does not emulate another architecture.")
	}
	for _, node := range fitting {
		if !freshNode(cluster, node, now) && nodenetwork.Connected(node) {
			// A Node that just reconnected has the data of before its outage. Like EnsureNodeAcceptsDeployment, read it again.
			_ = clusternode.RefreshInformation(ctx, s, clusternode.Link(), node)
			if refreshed, err := models.First[models.Node](dbCtx, "", "id=$1", node.ID); err != nil {
				return nil, err
			} else if refreshed != nil {
				node = refreshed
			}
		}
		if healthyForReplica(cluster, node, now) {
			return node, nil
		}
	}
	return nil, refusal("The cluster has no workload server that can accept a deployment.")
}

func refusal(message string) error {
	return &workload.Refusal{Message: message}
}
