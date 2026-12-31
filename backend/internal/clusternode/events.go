package clusternode

import (
	"context"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/nodelink"
	"app/models"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

// StoreStatus stores a status of a workload in the transaction of the unit.
type StoreStatus func(u *apiwrite.Unit, node *models.Node, status *controlv1.WorkloadStatus) error

// Events start the work that a message of Sentinel needs. The jobs run in the worker.
func Events(s *apiwrite.Service, store StoreStatus) nodelink.Events {
	with := func(ctx context.Context, uuid string, fn func(u *apiwrite.Unit, node *models.Node) error) error {
		return s.InTx(ctx, func(u *apiwrite.Unit) error {
			node, err := models.First[models.Node](u.Ctx, "", "uuid=$1", uuid)
			if err != nil || node == nil {
				return err
			}
			return fn(u, node)
		})
	}
	return nodelink.Events{
		Connected: func(ctx context.Context, uuid string, _ nodelink.Set) error {
			return with(ctx, uuid, func(u *apiwrite.Unit, node *models.Node) error {
				if node.NodeClusterID != nil {
					u.Dispatch(NetworkJob(*node.NodeClusterID, node.ID))
				}
				u.Dispatch(SetJob(node.ID, true, 0))
				if LeavePending(node) {
					u.Dispatch(LeaveJob(node.ID))
				}
				return nil
			})
		},
		Heartbeat: func(ctx context.Context, uuid string, set nodelink.Set) error {
			return with(ctx, uuid, func(u *apiwrite.Unit, node *models.Node) error {
				hash := ""
				if node.WorkloadSetHash != nil {
					hash = *node.WorkloadSetHash
				}
				if int64(set.Generation) != node.WorkloadSetGeneration || set.Hash != hash {
					// A change can be on its way, so the job looks again after a short time.
					u.Dispatch(SetJob(node.ID, false, 15*time.Second))
				}
				return nil
			})
		},
		Status: func(ctx context.Context, uuid string, status *controlv1.WorkloadStatus) error {
			return with(ctx, uuid, func(u *apiwrite.Unit, node *models.Node) error { return store(u, node, status) })
		},
		RuntimeChanged: func(ctx context.Context, uuid string) error {
			return with(ctx, uuid, func(u *apiwrite.Unit, node *models.Node) error {
				u.Dispatch(ContainersJob(node.ID, true))
				return nil
			})
		},
	}
}

// NetworkJob brings the private network of the Nodes to the revision that the cluster wants. Without Nodes it takes all.
func NetworkJob(cluster int64, nodes ...int64) handoff.Job {
	args := handoff.Args{"clusterId": cluster}
	if len(nodes) > 0 {
		args["nodeIds"] = nodes
	}
	return handoff.Job{Class: `App\Jobs\ReconcileNodeClusterNetworkJob`, Args: args}
}

// SetJob sends the desired workload set when the Node has another one.
func SetJob(node int64, reconnected bool, delay time.Duration) handoff.Job {
	return handoff.Job{Class: `App\Jobs\SyncNodeWorkloadSetJob`, Args: handoff.Args{"nodeId": node, "reconnected": reconnected}, Delay: delay}
}

// ContainersJob reads the containers of the Node. A run for an event does not wait behind the one of each minute.
func ContainersJob(node int64, event bool) handoff.Job {
	return handoff.Job{Class: `App\Jobs\RefreshNodeContainersJob`, Args: handoff.Args{"nodeId": node, "forStatusEvent": event}}
}

// LeaveJob removes the network of a cluster from a Node that was offline when it left.
func LeaveJob(node int64) handoff.Job {
	return handoff.Job{Class: `App\Jobs\CompleteNodeClusterLeaveJob`, Args: handoff.Args{"nodeId": node}}
}

// LeavePending tells whether the Node still has the network of a cluster that it left.
func LeavePending(node *models.Node) bool {
	value, _ := node.NetworkPendingLeave.Decode().(*apiwrite.Map)
	return value != nil
}
