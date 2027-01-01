package nodefailover

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodenetwork"
	"app/internal/nodescale"
	"app/internal/phptime"
	"app/internal/remote"
	"app/internal/workload"
	"app/models"
)

type placementRow struct {
	NodeID   int64 `db:"node_id"`
	Instance int64 `db:"instance"`
}

func workloadPlacements(ctx context.Context, workloadID int64) ([]placementRow, error) {
	rows, err := models.Select[placementRow](ctx, "SELECT node_id, instance FROM node_workload_nodes WHERE node_workload_id=$1 ORDER BY node_id, instance", workloadID)
	if err != nil {
		return nil, err
	}
	list := make([]placementRow, len(rows))
	for i, row := range rows {
		if row != nil {
			list[i] = *row
		}
	}
	return list, nil
}

func selectedNodeIDs(ctx context.Context, workloadID int64) ([]int64, error) {
	return models.Pluck[models.Node, int64](ctx, "id", "id",
		"id IN (SELECT node_id FROM node_workload_selected_nodes WHERE node_workload_id=$1)", workloadID)
}

func runsWorkloadsNode(node *models.Node) bool {
	return node.Role == "worker" || node.Role == "controller-worker"
}

func freshNode(cluster *models.NodeCluster, node *models.Node, now time.Time) bool {
	metadata := clusternode.Metadata(node)
	raw := ""
	if value := metadata.Get("received_at"); value != nil {
		raw = apiwrite.String(value)
	}
	if raw == "" {
		raw = apiwrite.String(metadata.Get("collected_at"))
	}
	at, ok := phptime.Parse(raw)
	return ok && now.Sub(at) <= time.Duration(cluster.ResourceStaleAfterMinutes)*time.Minute
}

func nodeNumber(metadata *apiwrite.Map, key string) (float64, bool) {
	value := metadata.Get(key)
	if apiwrite.Blank(value) {
		return 0, false
	}
	n := apiwrite.Float(value)
	return n, n >= 0
}

func freeMemory(node *models.Node) float64 {
	metadata := clusternode.Metadata(node)
	if free, ok := nodeNumber(metadata, "memory_available_bytes"); ok {
		return free
	}
	total, hasTotal := nodeNumber(metadata, "memory_bytes")
	used, hasUsed := nodeNumber(metadata, "memory_used_bytes")
	if hasTotal && hasUsed {
		return total - used
	}
	return 0
}

// healthyForReplica is the placement check of EnsureNodeAcceptsDeployment without reservations.
func healthyForReplica(cluster *models.NodeCluster, node *models.Node, now time.Time) bool {
	if !runsWorkloadsNode(node) || !node.IsUsable || !node.IsReachable || !nodenetwork.Deployable(cluster, node) || !freshNode(cluster, node, now) {
		return false
	}
	metadata := clusternode.Metadata(node)
	cpu, hasCPU := nodeNumber(metadata, "cpu_usage_percent")
	memory, _ := nodeNumber(metadata, "memory_bytes")
	memoryUsed, hasMemory := nodeNumber(metadata, "memory_used_bytes")
	disk, _ := nodeNumber(metadata, "disk_total_bytes")
	diskFree, hasDisk := nodeNumber(metadata, "disk_available_bytes")
	if !hasCPU || !hasMemory || !hasDisk || memory == 0 || disk == 0 {
		return false
	}
	for _, usage := range []struct {
		percent float64
		limit   int64
	}{
		{cpu, cluster.CPUPressureThreshold},
		{memoryUsed / memory * 100, cluster.MemoryPressureThreshold},
		{(disk - min(diskFree, disk)) / disk * 100, cluster.DiskPressureThreshold},
	} {
		if usage.percent >= float64(usage.limit) {
			return false
		}
	}
	return true
}

func architectureFits(ctx context.Context, node *models.Node, revision *models.NodeWorkloadRevision) (bool, error) {
	if node == nil {
		return false, nil
	}
	own := workload.Architecture(node)
	if own == "" {
		return true, nil
	}
	image := imageText(revision.Image)
	condition, args := "node_workload_id=$1 AND status='succeeded' AND architecture IS NOT NULL", []any{revision.NodeWorkloadID}
	if _, after, found := strings.Cut(image, "@"); found {
		condition += " AND image_digest=$2"
		args = append(args, after)
	} else {
		condition += " AND image=$2"
		args = append(args, image)
	}
	build, err := models.First[models.NodeBuild](ctx, "id DESC", condition, args...)
	if err != nil {
		return false, err
	}
	if build == nil || build.Architecture == nil || *build.Architecture == "" {
		return true, nil
	}
	return *build.Architecture == own, nil
}

// replaceReplicas replaces the replicas of a workload with more than 1 replica on the offline Node
// with placements on other allowed servers by the spread rule, one at a time, then detaches the
// replaced placements on the Node (decision 0042).
func replaceReplicas(ctx context.Context, s *apiwrite.Service, cache remote.Cache, source *models.Node, workloadRow *models.NodeWorkload) error {
	placements, err := workloadPlacements(ctx, workloadRow.ID)
	if err != nil {
		return err
	}
	lost := 0
	for _, p := range placements {
		if p.NodeID == source.ID {
			lost++
		}
	}
	lastError := ""
	added, err := nodescale.AddReplicas(ctx, s, workloadRow.ID, int64(lost), nil, nil, []int64{source.ID})
	if err != nil {
		lastError = err.Error()
	}
	placements, err = workloadPlacements(ctx, workloadRow.ID)
	if err != nil {
		return err
	}
	others := 0
	for _, p := range placements {
		if p.NodeID != source.ID {
			others++
		}
	}
	var gone []int64
	if others > 0 {
		onSource := []placementRow{}
		for _, p := range placements {
			if p.NodeID == source.ID {
				onSource = append(onSource, p)
			}
		}
		slices.SortStableFunc(onSource, func(a, b placementRow) int { return cmp.Compare(b.Instance, a.Instance) })
		for i := 0; i < len(onSource) && i < len(added); i++ {
			gone = append(gone, onSource[i].Instance)
		}
	}
	if len(gone) > 0 {
		routed, err := receivesClusterTraffic(ctx, workloadRow)
		if err != nil {
			return err
		}
		err = s.InTx(ctx, func(u *apiwrite.Unit) error {
			if source.NodeClusterID != nil {
				if _, err := models.Lock[models.NodeCluster](u.Ctx, *source.NodeClusterID); err != nil {
					return err
				}
			}
			if _, err := models.Lock[models.Node](u.Ctx, source.ID); err != nil {
				return err
			}
			if _, err := models.Lock[models.NodeWorkload](u.Ctx, workloadRow.ID); err != nil {
				return err
			}
			for _, instance := range gone {
				if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM node_workload_nodes WHERE node_workload_id=$1 AND node_id=$2 AND instance=$3`,
					workloadRow.ID, source.ID, instance); err != nil {
					return err
				}
			}
			u.Dispatch(handoff.Job{Class: `App\Jobs\SyncNodeWorkloadSetJob`, Args: handoff.Args{"nodeId": source.ID}})
			if routed && source.NodeClusterID != nil {
				if _, err := nodenetwork.Queue(u, *source.NodeClusterID); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if len(added) > 0 {
		replaced, err := getReplaced(ctx, cache, source)
		if err != nil {
			return err
		}
		labels := make([]string, len(added))
		for i, item := range added {
			labels[i] = item.Label()
		}
		entry := replacedEntry{workloadRow.ID, workloadRow.Name, strings.Join(labels, ", ")}
		found := false
		for i := range replaced {
			if replaced[i].id == workloadRow.ID {
				replaced[i] = entry
				found = true
			}
		}
		if !found {
			replaced = append(replaced, entry)
		}
		if err := putReplaced(ctx, cache, source, replaced); err != nil {
			return err
		}
	}
	if len(added) < lost {
		reason := lastError
		if reason == "" {
			reason = "No other server can run its replicas."
		}
		reason = strings.TrimSpace(reason + " It runs with " + strconv.Itoa(others) + " of " + strconv.FormatInt(workloadRow.Replicas, 10) + " replicas until a server is free.")
		if err := recordFailure(ctx, cache, source, workloadRow, reason); err != nil {
			return err
		}
	}
	return nil
}
