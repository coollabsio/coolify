package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodenetwork"
	"app/internal/phpserialize"
	"app/internal/phptime"
	"app/models"
)

const (
	nodeHealthGraceSeconds              = 60
	nodeHealthNetworkGraceSeconds       = 300
	nodeHealthFailoverRunLimitSeconds   = 10800
	nodeHealthFailoverRunning           = "running"
	nodeHealthNetworkUnhealthyKeyPrefix = "node-cluster-network-unhealthy-since:"
)

func init() {
	live.Register("NotifyNodeHealthJob", nodeHealthJob, live.Options{Tries: 1, Timeout: time.Minute, Unique: &live.Unique{For: 2 * time.Minute}})
	live.Register("NotifyNodeWorkloadStoppedJob", nodeStoppedWorkloadJob, live.Options{Tries: 1, Wait: 2 * time.Minute})
}

type nodeHealthNotification struct {
	team  int64
	class string
	args  handoff.Args
}

type nodeHealthAction struct {
	notification *nodeHealthNotification
	dnsCluster   *int64
}

// nodeHealthJob is NotifyNodeHealthJob::handle(): it checks the reachability of the usable Nodes and the
// state of the cluster networks that are unhealthy or still marked as notified.
func nodeHealthJob(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	if err := nodeHealthNodes(ctx, d); err != nil {
		return err
	}
	return nodeHealthClusters(ctx, d)
}

func nodeHealthNodes(ctx context.Context, d *live.Deps) error {
	var last int64
	first := true
	for {
		condition := "is_usable"
		var args []any
		if !first {
			condition += " AND id>$1"
			args = []any{last}
		}
		nodes, err := models.List[models.Node](d.Write.Context(ctx), "id LIMIT 500", condition, args...)
		if err != nil {
			return err
		}
		if len(nodes) == 0 {
			return nil
		}
		first = false
		last = nodes[len(nodes)-1].ID
		for _, node := range nodes {
			if err := nodeHealthNode(ctx, d, node.ID); err != nil {
				return err
			}
		}
	}
}

func nodeHealthNode(ctx context.Context, d *live.Deps, id int64) error {
	var action nodeHealthAction
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.First[models.Node](u.Ctx, "", "id=$1", id)
		if err != nil || node == nil || !node.IsUsable {
			return err
		}
		now := u.Now()
		stamp := phptime.DateTime(now)
		if node.IsReachable {
			staleRun := node.FailoverState != nil && *node.FailoverState == nodeHealthFailoverRunning &&
				(node.FailoverStartedAt == nil || node.FailoverStartedAt.Before(now.Add(-nodeHealthFailoverRunLimitSeconds*time.Second)))
			if node.FailoverState != nil && (*node.FailoverState != nodeHealthFailoverRunning || staleRun) {
				if _, err := u.Tx.ExecContext(u.Ctx,
					`UPDATE nodes SET failover_state=NULL, failover_started_at=NULL, updated_at=$3 WHERE id=$1 AND failover_state=$2`,
					node.ID, *node.FailoverState, stamp); err != nil {
					return err
				}
			}
			if node.UnreachableNotifiedAt != nil {
				claimed, err := nodeHealthUpdate(u,
					`UPDATE nodes SET unreachable_since=NULL, unreachable_notified_at=NULL, updated_at=$2 WHERE id=$1 AND unreachable_notified_at IS NOT NULL`,
					node.ID, stamp)
				if err != nil || !claimed {
					return err
				}
				action.notification = &nodeHealthNotification{node.TeamID, `Node\Reachable`, handoff.Args{"node": handoff.Model("Node", node.ID)}}
				action.dnsCluster = nodeHealthIngressCluster(node)
				return nil
			}
			if node.UnreachableSince != nil {
				_, err := u.Tx.ExecContext(u.Ctx, `UPDATE nodes SET unreachable_since=NULL, updated_at=$2 WHERE id=$1`, node.ID, stamp)
				return err
			}
			return nil
		}
		if node.UnreachableNotifiedAt != nil {
			return nil
		}
		if node.UnreachableSince == nil {
			_, err := u.Tx.ExecContext(u.Ctx,
				`UPDATE nodes SET unreachable_since=$2, updated_at=$2 WHERE id=$1 AND unreachable_since IS NULL`, node.ID, stamp)
			return err
		}
		if node.UnreachableSince.After(now.Add(-nodeHealthGraceSeconds * time.Second)) {
			return nil
		}
		claimed, err := nodeHealthUpdate(u,
			`UPDATE nodes SET unreachable_notified_at=$2, updated_at=$2 WHERE id=$1 AND unreachable_notified_at IS NULL`,
			node.ID, stamp)
		if err != nil || !claimed {
			return err
		}
		action.notification = &nodeHealthNotification{node.TeamID, `Node\Unreachable`, handoff.Args{"node": handoff.Model("Node", node.ID)}}
		action.dnsCluster = nodeHealthIngressCluster(node)
		return nil
	})
	if err != nil {
		return err
	}
	if action.notification != nil {
		if err := d.ServerEnv().Notify(ctx, action.notification.team, action.notification.class, action.notification.args); err != nil {
			return err
		}
	}
	if action.dnsCluster != nil {
		return nodeHealthSyncDNS(ctx, d, *action.dnsCluster)
	}
	return nil
}

func nodeHealthIngressCluster(node *models.Node) *int64 {
	if !node.IsIngress || node.NodeClusterID == nil {
		return nil
	}
	id := *node.NodeClusterID
	return &id
}

// nodeHealthSyncDNS queues SyncNodeClusterDnsRecordsJob when it has a Go handler. The port of that job is still pending.
func nodeHealthSyncDNS(ctx context.Context, d *live.Deps, clusterID int64) error {
	const class = `App\Jobs\SyncNodeClusterDnsRecordsJob`
	if !live.Handles(class) {
		return nil
	}
	return d.Queue.Push(ctx, handoff.Job{Class: class, Args: handoff.Args{"clusterId": clusterID}})
}

func nodeHealthUpdate(u *apiwrite.Unit, query string, args ...any) (bool, error) {
	result, err := u.Tx.ExecContext(u.Ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func nodeHealthClusters(ctx context.Context, d *live.Deps) error {
	var last int64
	first := true
	for {
		condition := "(network_unhealthy_notified_at IS NOT NULL OR network_status IN ('error','failed','degraded'))"
		var args []any
		if !first {
			condition += " AND id>$1"
			args = []any{last}
		}
		clusters, err := models.List[models.NodeCluster](d.Write.Context(ctx), "id LIMIT 100", condition, args...)
		if err != nil {
			return err
		}
		if len(clusters) == 0 {
			return nil
		}
		first = false
		last = clusters[len(clusters)-1].ID
		for _, cluster := range clusters {
			if err := nodeHealthCluster(ctx, d, cluster.ID); err != nil {
				return err
			}
		}
	}
}

func nodeHealthCluster(ctx context.Context, d *live.Deps, id int64) error {
	cluster, err := models.First[models.NodeCluster](d.Write.Context(ctx), "", "id=$1", id)
	if err != nil || cluster == nil {
		return err
	}
	status := cluster.NetworkStatus
	switch status {
	case "error", "failed", "degraded":
		now := d.Now().Unix()
		key := fmt.Sprintf("%s%d", nodeHealthNetworkUnhealthyKeyPrefix, cluster.ID)
		cache := d.Cache()
		outage, err := cache.GetValue(ctx, key)
		if err != nil {
			return err
		}
		since := now
		if outage != nil && outage.Kind() == phpserialize.Array {
			seen := int64(0)
			if value := outage.Get("seen"); value != nil {
				if n, ok := value.Integer(); ok {
					seen = n
				}
			}
			if now-seen <= 2*nodeHealthNetworkGraceSeconds {
				if value := outage.Get("since"); value != nil {
					if n, ok := value.Integer(); ok {
						since = n
					}
				} else {
					since = 0
				}
			}
		}
		state := phpserialize.List()
		state.Set("since", phpserialize.Number(since))
		state.Set("seen", phpserialize.Number(now))
		if err := cache.PutValue(ctx, key, state, time.Hour); err != nil {
			return err
		}
		if now-since < nodeHealthNetworkGraceSeconds {
			return nil
		}
		var notification *nodeHealthNotification
		err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			cluster, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", id)
			if err != nil || cluster == nil || cluster.NetworkUnhealthyNotifiedAt != nil {
				return err
			}
			claimed, err := nodeHealthUpdate(u,
				`UPDATE node_clusters SET network_unhealthy_notified_at=$2, updated_at=$2 WHERE id=$1 AND network_unhealthy_notified_at IS NULL`,
				cluster.ID, phptime.DateTime(u.Now()))
			if err != nil || !claimed {
				return err
			}
			names, err := nodeHealthAffectedNodeNames(u, cluster)
			if err != nil {
				return err
			}
			notification = &nodeHealthNotification{cluster.TeamID, `Node\ClusterNetworkUnhealthy`, handoff.Args{
				"cluster": handoff.Model("NodeCluster", cluster.ID), "networkStatus": status, "affectedNodeNames": names,
			}}
			return nil
		})
		if err != nil || notification == nil {
			return err
		}
		return d.ServerEnv().Notify(ctx, notification.team, notification.class, notification.args)
	case "active", "applied":
		var claimed bool
		err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			var err error
			claimed, err = nodeHealthUpdate(u,
				`UPDATE node_clusters SET network_unhealthy_notified_at=NULL, updated_at=$2 WHERE id=$1 AND network_unhealthy_notified_at IS NOT NULL`,
				id, phptime.DateTime(u.Now()))
			return err
		})
		if err != nil || !claimed {
			return err
		}
		return d.ServerEnv().Notify(ctx, cluster.TeamID, `Node\ClusterNetworkRecovered`, handoff.Args{"cluster": handoff.Model("NodeCluster", id)})
	case "pending":
		if cluster.NetworkUnhealthyNotifiedAt == nil {
			return nil
		}
		return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			exists, err := models.Exists[models.Node](u.Ctx, "node_cluster_id=$1", id)
			if err != nil || exists {
				return err
			}
			_, err = nodeHealthUpdate(u,
				`UPDATE node_clusters SET network_unhealthy_notified_at=NULL, updated_at=$2 WHERE id=$1 AND network_unhealthy_notified_at IS NOT NULL`,
				id, phptime.DateTime(u.Now()))
			return err
		})
	}
	return nil
}

func nodeHealthAffectedNodeNames(u *apiwrite.Unit, cluster *models.NodeCluster) ([]string, error) {
	nodes, err := models.List[models.Node](u.Ctx, "name", "node_cluster_id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, node := range nodes {
		if nodenetwork.NodeState(cluster, node) != "converged" {
			names = append(names, node.Name)
		}
	}
	return names, nil
}

type nodeStoppedArgs struct {
	NodeID     int64 `json:"nodeId"`
	WorkloadID int64 `json:"workloadId"`
	Instance   int64 `json:"instance"`
}

// nodeStoppedWorkloadJob is NotifyNodeWorkloadStoppedJob::handle(): it tells the team when Sentinel could not
// start a container again after it failed, unless a user operation runs for the same replica.
func nodeStoppedWorkloadJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args nodeStoppedArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	instance := args.Instance
	if instance == 0 {
		instance = 1
	}
	workload, err := models.First[models.NodeWorkload](d.Write.Context(ctx), "", "id=$1", args.WorkloadID)
	if err != nil || workload == nil || workload.DesiredState != "running" {
		return err
	}
	entry, err := models.First[models.NodeWorkloadSetEntry](d.Write.Context(ctx), "",
		"node_id=$1 AND node_workload_id=$2 AND instance=$3", args.NodeID, workload.ID, instance)
	// Between two starts Sentinel reports "stopped". The user did not stop it, because the desired state is "running".
	if err != nil || entry == nil || entry.Status == nil || *entry.Status != "failed" && *entry.Status != "stopped" {
		return err
	}
	operations, err := models.List[models.NodeOperation](d.Write.Context(ctx), "id",
		"node_id=$1 AND node_workload_id=$2 AND status IN ('queued','dispatched','running','verifying','uncertain')", args.NodeID, workload.ID)
	if err != nil {
		return err
	}
	for _, operation := range operations {
		if nodeStoppedOperationInstance(operation) == instance {
			return nil
		}
	}
	exists, err := models.Exists[models.Team](d.Write.Context(ctx), "id=$1", workload.TeamID)
	if err != nil || !exists {
		return err
	}
	return d.ServerEnv().Notify(ctx, workload.TeamID, `Application\StatusChanged`, handoff.Args{"resource": handoff.Model("NodeWorkload", workload.ID)})
}

func nodeStoppedOperationInstance(operation *models.NodeOperation) int64 {
	value, ok := operation.Request.Decode().(*apiwrite.Map)
	if !ok || value == nil {
		return 1
	}
	return max(1, apiwrite.Int(value.Get("instance")))
}
