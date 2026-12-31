package nodeimage

import (
	"context"
	"slices"

	"app/internal/clusternode"
	"app/internal/nodeadmin"
	"app/internal/nodenetwork"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

// Available tells whether a deploy of a local image finds it (decision 0030): every server of the application ran the image and the image
// cleanup keeps it there, or an online server of the cluster that built or ran it keeps it and can serve it to the others.
func Available(ctx context.Context, workload *models.NodeWorkload, image string) (bool, error) {
	nodes, err := models.ListOwned[models.Node](ctx, workload.TeamID, "id",
		"id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$2)", workload.ID)
	if err != nil || len(nodes) == 0 {
		return false, err
	}
	ran, err := models.Pluck[models.NodeOperation, int64](ctx, "node_id", "id", `node_workload_id=$1 AND command_type IN ('workload.deploy.v1','workload.move.v1')
		AND status='succeeded' AND node_workload_revision_id IN (SELECT id FROM node_workload_revisions WHERE node_workload_id=$1 AND image=$2)`, workload.ID, image)
	if err != nil {
		return false, err
	}
	keep := map[int64]bool{}
	keeps := func(node *models.Node) (bool, error) {
		if kept, ok := keep[node.ID]; ok {
			return kept, nil
		}
		list, err := nodeadmin.ImageCleanupKeepList(ctx, node)
		if err != nil {
			return false, err
		}
		kept := slices.Contains(list, image)
		keep[node.ID] = kept
		return kept, nil
	}
	every := true
	for _, node := range nodes {
		if every = slices.Contains(ran, node.ID); every {
			if every, err = keeps(node); err != nil {
				return false, err
			}
		}
		if !every {
			break
		}
	}
	if every {
		return true, nil
	}

	first := nodes[0]
	if first.NodeClusterID == nil {
		return false, nil
	}
	builders, err := models.Pluck[models.NodeBuild, *int64](ctx, "node_id", "id DESC",
		"node_workload_id=$1 AND image=$2 AND status='succeeded'", workload.ID, image)
	if err != nil {
		return false, err
	}
	ids := ran
	for _, id := range builders {
		if id != nil {
			ids = append(ids, *id)
		}
	}
	if len(ids) == 0 {
		return false, nil
	}
	sources, err := models.ListOwned[models.Node](ctx, workload.TeamID, "id", "id=ANY($2) AND node_cluster_id=$3", ids, *first.NodeClusterID)
	if err != nil {
		return false, err
	}
	for _, source := range sources {
		if !nodenetwork.Connected(source) {
			continue
		}
		if supported, _ := clusternode.Supports(source, protocol.CapabilityImageServe); !supported {
			continue
		}
		kept, err := keeps(source)
		if err != nil {
			return false, err
		}
		if kept {
			return true, nil
		}
	}
	return false, nil
}
