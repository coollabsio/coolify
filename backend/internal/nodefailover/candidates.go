package nodefailover

import (
	"context"
	"strings"

	"app/internal/phpvalue"
	"app/models"
)

// workloadsOn are the running workloads placed on the Node, stack services first, by id. A stopped
// workload stays where it is, because a move starts it.
func workloadsOn(ctx context.Context, node *models.Node) ([]*models.NodeWorkload, error) {
	return models.List[models.NodeWorkload](ctx, "CASE WHEN node_stack_id IS NULL THEN 1 ELSE 0 END, id",
		"desired_state='running' AND id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=$1)", node.ID)
}

// skipReason is why a workload on the offline Node stays there, or "" when it fails over.
func skipReason(ctx context.Context, workload *models.NodeWorkload) (string, error) {
	if workload.PreviewOfID != nil {
		return "preview", nil
	}
	if workload.DatabaseType != nil && strings.TrimSpace(*workload.DatabaseType) != "" {
		return "A database has its data on the offline server.", nil
	}
	enabled := workload.IsFailoverEnabled
	if workload.NodeStackID != nil {
		stack, err := models.First[models.NodeStack](ctx, "", "id=$1", *workload.NodeStackID)
		if err != nil {
			return "", err
		}
		enabled = stack == nil || stack.IsFailoverEnabled
	}
	if !enabled {
		return "Automatic failover is off.", nil
	}
	group, err := volumeGroup(ctx, workload)
	if err != nil {
		return "", err
	}
	for _, member := range group {
		withData, err := hasVolumesWithData(ctx, member)
		if err != nil {
			return "", err
		}
		if withData {
			return "It has volume data on the offline server.", nil
		}
	}
	return "", nil
}

// candidates are the workloads on the Node that fail over.
func candidates(ctx context.Context, node *models.Node) ([]*models.NodeWorkload, error) {
	list, err := workloadsOn(ctx, node)
	if err != nil {
		return nil, err
	}
	out := []*models.NodeWorkload{}
	for _, workload := range list {
		reason, err := skipReason(ctx, workload)
		if err != nil {
			return nil, err
		}
		if reason == "" {
			out = append(out, workload)
		}
	}
	return out, nil
}

// hasVolumesWithData tells whether a volume that the workload owns or mounts has data on a Node.
func hasVolumesWithData(ctx context.Context, workload *models.NodeWorkload) (bool, error) {
	own, err := models.Exists[models.NodeVolume](ctx, "node_workload_id=$1 AND node_id IS NOT NULL", workload.ID)
	if err != nil || own {
		return own, err
	}
	mounted, err := models.Select[int64](ctx, `SELECT m.node_workload_id FROM node_volume_mounts m
 JOIN node_volumes v ON v.id=m.node_volume_id WHERE m.node_workload_id=$1 AND v.node_id IS NOT NULL LIMIT 1`, workload.ID)
	return len(mounted) > 0, err
}

type volumeMount struct {
	Volume   int64 `db:"node_volume_id"`
	Workload int64 `db:"node_workload_id"`
}

// volumeGroup is NodeWorkload::volumeGroup(): the stack services that share a volume with this one,
// directly or through another service, with this workload first.
func volumeGroup(ctx context.Context, workload *models.NodeWorkload) ([]*models.NodeWorkload, error) {
	if workload.NodeStackID == nil {
		return []*models.NodeWorkload{workload}, nil
	}
	mounts, err := models.Select[volumeMount](ctx, `SELECT m.node_volume_id, m.node_workload_id FROM node_volume_mounts m
 JOIN node_workloads w ON w.id=m.node_workload_id WHERE w.node_stack_id=$1`, *workload.NodeStackID)
	if err != nil {
		return nil, err
	}
	ids := map[int64]bool{workload.ID: true}
	for {
		volumes := map[int64]bool{}
		for _, mount := range mounts {
			if ids[mount.Workload] {
				volumes[mount.Volume] = true
			}
		}
		before := len(ids)
		for _, mount := range mounts {
			if volumes[mount.Volume] {
				ids[mount.Workload] = true
			}
		}
		if len(ids) == before {
			break
		}
	}
	if len(ids) == 1 {
		return []*models.NodeWorkload{workload}, nil
	}
	others, err := models.List[models.NodeWorkload](ctx, "id", "id IN (SELECT id FROM node_workloads WHERE node_stack_id=$1)", *workload.NodeStackID)
	if err != nil {
		return nil, err
	}
	list := []*models.NodeWorkload{workload}
	for _, other := range others {
		if other.ID != workload.ID && ids[other.ID] {
			list = append(list, other)
		}
	}
	return list, nil
}

// receivesClusterTraffic is NodeWorkload::receivesClusterTraffic().
func receivesClusterTraffic(ctx context.Context, workload *models.NodeWorkload) (bool, error) {
	if len(phpvalue.Items(workload.DomainRoutes.Decode())) > 0 || workload.NodeStackID != nil {
		return true, nil
	}
	ports, err := models.Exists[models.NodePublishedPort](ctx, "node_workload_id=$1", workload.ID)
	if err != nil || ports {
		return ports, err
	}
	if !workload.IsOutboundEnabled {
		return true, nil
	}
	if workload.PreviewOfID != nil {
		parent, err := models.First[models.NodeWorkload](ctx, "", "id=$1", *workload.PreviewOfID)
		if err != nil {
			return false, err
		}
		if parent != nil && !parent.IsOutboundEnabled {
			return true, nil
		}
	}
	return false, nil
}
