package nodescale

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodenetwork"
	"app/internal/workload"
	"app/models"
)

var containerReplica = regexp.MustCompile(`\Acoolify-[^-]+-([1-9]\d*)-(?:main|next)\z`)

type removeState struct {
	online    bool
	active    bool // An operation changes a container of the workload now.
	othersRun bool
}

func containerInstance(name string) int64 {
	if match := containerReplica.FindStringSubmatch(name); match != nil {
		if n, err := strconv.ParseInt(match[1], 10, 64); err == nil {
			return n
		}
	}
	return 1
}

// RemoveReplica removes one replica (Node, instance) of a workload after its number of replicas went
// down or its server left the selection (decision 0042). It waits while another replica deploys,
// and keeps the replica when no other one runs; another instance on the same server counts as
// another replica. Sentinel drains the endpoint while the other replicas serve, then removes the
// container. Then Coolify removes the placement, and only this one. An offline server gets no
// command: the desired set that it gets when it connects again no longer has the placement.
//
// wait is true when the job should run again later (live.Release). Call it without a transaction.
func RemoveReplica(ctx context.Context, s *apiwrite.Service, workloadID, nodeID int64, requestedBy *int64, instance int64) (wait bool, err error) {
	state, err := loadRemoveState(ctx, s, workloadID, nodeID, instance)
	if err != nil || state == nil {
		return false, err
	}
	if state.active {
		return true, nil
	}
	if state.online {
		if !state.othersRun {
			return false, nil // The new replica did not start, so the old one keeps serving. The servers page shows it.
		}
		if err := workload.RemoveReplica(ctx, s, clusternode.Link(), workloadID, nodeID, instance, requestedBy); err != nil {
			if _, refused := errors.AsType[*workload.Refusal](err); !refused {
				return false, err
			}
			// The placement goes anyway. The next desired set of the server removes the container.
			log.Printf("nodescale: server %d did not confirm the removal of a replica of workload %d: %v", nodeID, workloadID, err)
		}
	}
	return false, detach(ctx, s, workloadID, nodeID, instance)
}

func loadRemoveState(ctx context.Context, s *apiwrite.Service, workloadID, nodeID, instance int64) (state *removeState, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		work, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
		if err != nil || work == nil {
			return err
		}
		node, err := models.First[models.Node](u.Ctx, "", "id=$1", nodeID)
		if err != nil || node == nil {
			return err
		}
		placements, err := Placements(u.Ctx, workloadID)
		if err != nil {
			return err
		}
		selection, err := selectedNodeIDs(u.Ctx, workloadID)
		if err != nil {
			return err
		}
		keep, remove := Plan(placements, max(1, work.Replicas), selection)
		found := false
		for _, place := range remove {
			if place.Node != nil && place.Node.ID == nodeID && place.Instance == instance {
				found = true
				break
			}
		}
		if !found {
			return nil
		}
		active, err := models.Exists[models.NodeOperation](u.Ctx,
			"node_workload_id=$1 AND command_type IN ($2,$3) AND status IN ('queued','dispatched','running','verifying','uncertain')", workloadID, deployCommand, lifecycleCommand)
		if err != nil {
			return err
		}
		state = &removeState{online: !Offline(node), active: active, othersRun: work.DesiredState != running}
		keepKeys := map[string]bool{}
		keepNodes := map[int64]bool{}
		for _, place := range keep {
			if place.Node != nil {
				keepKeys[fmt.Sprintf("%d:%d", place.Node.ID, place.Instance)] = true
				keepNodes[place.Node.ID] = true
			}
		}
		if state.online && len(keepNodes) > 0 {
			containers, err := models.List[models.NodeContainer](u.Ctx, "id", "node_workload_id=$1 AND is_managed AND state='running'", workloadID)
			if err != nil {
				return err
			}
			for _, container := range containers {
				if keepNodes[container.NodeID] && keepKeys[fmt.Sprintf("%d:%d", container.NodeID, containerInstance(container.Name))] {
					state.othersRun = true
					break
				}
			}
		}
		return nil
	})
	return state, err
}

// detach removes the placement, and only this one. The next set of the server no longer has the replica.
func detach(ctx context.Context, s *apiwrite.Service, workloadID, nodeID, instance int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.First[models.Node](u.Ctx, "", "id=$1", nodeID)
		if err != nil || node == nil {
			return err
		}
		if node.NodeClusterID != nil {
			if _, err := models.Lock[models.NodeCluster](u.Ctx, *node.NodeClusterID); err != nil {
				return err
			}
		}
		if _, err := models.Lock[models.Node](u.Ctx, nodeID); err != nil {
			return err
		}
		work, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil || work == nil {
			return err
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM node_workload_nodes WHERE node_workload_id=$1 AND node_id=$2 AND instance=$3`, workloadID, nodeID, instance); err != nil {
			return err
		}
		u.Dispatch(handoff.Job{Class: `App\Jobs\SyncNodeWorkloadSetJob`, Args: handoff.Args{"nodeId": nodeID}})
		traffic, err := ReceivesClusterTraffic(u, work)
		if err == nil && traffic && node.NodeClusterID != nil {
			// The address of the replica is gone, so every server drops it from its firewall.
			_, err = nodenetwork.Queue(u, *node.NodeClusterID)
		}
		return err
	})
}
