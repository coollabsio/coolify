package nodefailover

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodenetwork"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

type placementRow struct {
	NodeID   int64 `db:"node_id"`
	Instance int64 `db:"instance"`
}

type newPlacement struct {
	Node     *models.Node
	Instance int64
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

func placementLabel(node *models.Node, instance int64) string {
	if instance > 1 {
		return node.Name + " #" + strconv.FormatInt(instance, 10)
	}
	return node.Name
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

func deployedRevision(ctx context.Context, workloadID int64) (*models.NodeWorkloadRevision, error) {
	ids, err := models.Select[int64](ctx, `SELECT node_workload_revision_id FROM node_operations
 WHERE node_workload_id=$1 AND command_type='workload.deploy.v1' AND status='succeeded' AND node_workload_revision_id IS NOT NULL
 ORDER BY id DESC LIMIT 1`, workloadID)
	if err != nil || len(ids) == 0 || ids[0] == nil {
		return nil, err
	}
	return models.First[models.NodeWorkloadRevision](ctx, "", "id=$1", *ids[0])
}

// addReplicas places up to count more replicas of the workload, without the source Node, by the
// spread rule of decision 0042, and deploys the deployed revision on each. It is
// ScaleNodeWorkload::addReplicas() for automatic failover (no user).
func addReplicas(ctx context.Context, s *apiwrite.Service, source *models.Node, workloadID int64, count int) ([]newPlacement, error) {
	if count < 1 || source.NodeClusterID == nil {
		return nil, nil
	}
	if cluster, err := models.First[models.NodeCluster](s.Context(ctx), "", "id=$1", *source.NodeClusterID); err != nil {
		return nil, err
	} else if cluster != nil {
		nodes, err := models.List[models.Node](s.Context(ctx), "id", "node_cluster_id=$1 AND is_usable", cluster.ID)
		if err != nil {
			return nil, err
		}
		now := nowOf(s)
		for _, node := range nodes {
			if nodenetwork.Connected(node) && !freshNode(cluster, node, now) {
				_ = clusternode.RefreshInformation(ctx, s, clusternode.Link(), node)
			}
		}
	}
	var added []newPlacement
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		cluster, err := models.Lock[models.NodeCluster](u.Ctx, *source.NodeClusterID)
		if err != nil || cluster == nil {
			return err
		}
		members, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster.ID)
		if err != nil {
			return err
		}
		lockedNodes := map[int64]*models.Node{}
		for _, member := range members {
			locked, err := models.Lock[models.Node](u.Ctx, member.ID)
			if err != nil {
				return err
			}
			if locked != nil {
				lockedNodes[locked.ID] = locked
			}
		}
		workloadRow, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil || workloadRow == nil {
			return err
		}
		placements, err := workloadPlacements(u.Ctx, workloadID)
		if err != nil {
			return err
		}
		selected, err := selectedNodeIDs(u.Ctx, workloadID)
		if err != nil {
			return err
		}
		revision, err := models.First[models.NodeWorkloadRevision](u.Ctx, "id DESC", "node_workload_id=$1", workloadID)
		if err != nil || revision == nil {
			return err
		}
		perNode := map[int64]int{}
		used := map[int64]map[int64]bool{}
		for _, p := range placements {
			perNode[p.NodeID]++
			if used[p.NodeID] == nil {
				used[p.NodeID] = map[int64]bool{}
			}
			used[p.NodeID][p.Instance] = true
		}
		placedRevision := revision
		if workloadRow.DesiredState == "running" {
			if deployed, err := deployedRevision(u.Ctx, workloadID); err != nil {
				return err
			} else if deployed != nil {
				placedRevision = deployed
			} else {
				placedRevision = nil
			}
		} else {
			placedRevision = nil
		}

		for i := 0; i < count; i++ {
			type candidate struct {
				node *models.Node
				free float64
			}
			var list []candidate
			for _, member := range members {
				node := lockedNodes[member.ID]
				if node == nil || node.ID == source.ID || node.TeamID != workloadRow.TeamID {
					continue
				}
				if len(selected) > 0 && !slices.Contains(selected, node.ID) {
					continue
				}
				if !healthyForReplica(cluster, node, u.Now()) {
					continue
				}
				if fit, err := architectureFits(u.Ctx, node, revision); err != nil {
					return err
				} else if !fit {
					continue
				}
				if perNode[node.ID] > 0 {
					if supported, _ := clusternode.Supports(node, protocol.CapabilityWorkloadInstances); !supported {
						continue
					}
				}
				list = append(list, candidate{node, freeMemory(node)})
			}
			if len(list) == 0 {
				break
			}
			slices.SortStableFunc(list, func(a, b candidate) int {
				if c := cmp.Compare(perNode[a.node.ID], perNode[b.node.ID]); c != 0 {
					return c
				}
				if a.free != b.free {
					if a.free > b.free {
						return -1
					}
					return 1
				}
				return cmp.Compare(a.node.ID, b.node.ID)
			})
			node := list[0].node
			for _, capability := range []string{protocol.CapabilityWorkloadReconcile, protocol.CapabilityWorkloadRollingDeploy} {
				if supported, _ := clusternode.Supports(node, capability); !supported {
					return &workload.Refusal{Message: "Server " + node.Name + " needs a newer Sentinel for replicas."}
				}
			}
			instance := int64(1)
			for used[node.ID][instance] {
				instance++
			}
			if _, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO node_workload_nodes (node_workload_id, node_id, instance, created_at, updated_at) VALUES ($1, $2, $3, $4, $4)`,
				workloadID, node.ID, instance, u.Now()); err != nil {
				return err
			}
			if used[node.ID] == nil {
				used[node.ID] = map[int64]bool{}
			}
			used[node.ID][instance] = true
			perNode[node.ID]++
			added = append(added, newPlacement{node, instance})
			if placedRevision != nil {
				operation, _, err := clusternode.CreateOperation(u.Ctx, clusternode.Operation{
					Node: node.ID, Workload: &workloadID, Revision: &placedRevision.ID, Requester: nil,
					Command: "workload.deploy.v1",
					Key:     fmt.Sprintf("deploy:%s:%s:%s", node.UUID, placedRevision.UUID, phpvalue.UUID()),
					Request: apiwrite.M("revision_uuid", placedRevision.UUID, "configuration_hash", placedRevision.ConfigurationHash,
						"pull_policy", "missing", "instance", instance),
				})
				if err != nil {
					return err
				}
				u.Dispatch(handoff.Job{Class: `App\Jobs\DeployNodeWorkloadJob`, Args: handoff.Args{"operationId": operation.ID}})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return added, nil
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
	var added []newPlacement
	lastError := ""
	for i := 0; i < lost; i++ {
		list, err := addReplicas(ctx, s, source, workloadRow.ID, 1)
		if err != nil {
			lastError = err.Error()
			break
		}
		if len(list) == 0 {
			break
		}
		added = append(added, list...)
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
			labels[i] = placementLabel(item.Node, item.Instance)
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
