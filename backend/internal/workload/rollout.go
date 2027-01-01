package workload

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/models"
	"github.com/google/uuid"
)

// spot names a placement: the Node and the instance on it.
type spot struct{ node, instance int64 }

func (p *placement) spot() spot { return spot{p.Node, p.Instance} }

// A deployment updates the replicas of a workload one at a time (decision 0042). Each operation has the replicas after it in
// rollout_placements of its request, and finish starts the next one. Another end than a success stops there, so the other replicas keep
// their version.

func spotList(spots []spot) []any {
	list := make([]any, len(spots))
	for i, s := range spots {
		list[i] = []any{s.node, s.instance}
	}
	return list
}

func readSpots(values *apiwrite.Map) []spot {
	list, _ := values.Get("rollout_placements").([]any)
	var spots []spot
	for _, item := range list {
		if pair, _ := item.([]any); len(pair) == 2 {
			spots = append(spots, spot{apiwrite.Int(pair[0]), max(1, apiwrite.Int(pair[1]))})
		}
	}
	return spots
}

// targets are the placements that a deployment updates, in their order. wanted limits them to the replicas that a rollout has left. A
// replica that is gone is not in the answer.
func targets(ctx context.Context, workload int64, wanted []spot) ([]*placement, error) {
	placed, err := placements(ctx, "node_workload_id=$1", workload)
	if err != nil || wanted == nil {
		return placed, err
	}
	return slices.DeleteFunc(placed, func(p *placement) bool { return !slices.Contains(wanted, p.spot()) }), nil
}

func spotsOf(placed []*placement) []spot {
	spots := make([]spot, len(placed))
	for i, p := range placed {
		spots[i] = p.spot()
	}
	return spots
}

// DeployReplica deploys a revision on one new replica. It is no rollout, so it has no notification. The caller stored the placement in
// the same transaction.
func DeployReplica(u *apiwrite.Unit, workload, revision, node, instance int64, requester *int64) error {
	_, err := queueDeployment(u, u.Crypt, request{workload: workload, revision: &revision, requester: requester, pull: "missing", only: []spot{{node, instance}}, quiet: true})
	return err
}

// keepText tells the user which replicas a stopped rollout did not update.
func keepText(ctx context.Context, left []spot) (string, error) {
	if len(left) == 0 {
		return "", nil
	}
	ids := make([]int64, len(left))
	for i, s := range left {
		ids[i] = s.node
	}
	nodes, err := models.Related[models.Node](ctx, ids)
	if err != nil {
		return "", err
	}
	names := make([]string, len(left))
	for i, s := range left {
		names[i] = "a removed server"
		if node := nodes[s.node]; node != nil {
			names[i] = placementName(node.Name, s.instance)
		}
	}
	return " The deploy stopped here. The replicas on " + strings.Join(names, ", ") + " keep the previous version.", nil
}

func placementName(server string, instance int64) string {
	if instance > 1 {
		return fmt.Sprintf("%s #%d", server, instance)
	}
	return server
}

// finish ends an operation. It starts the deployment that waits for it, or the next replica of its rollout. The caller holds the lock
// of the Node.
func finish(u *apiwrite.Unit, id int64, to string, columns *apiwrite.Map) error {
	operation, err := clusternode.Transition(u, id, to, columns)
	if err != nil {
		return err
	}
	left := readSpots(object(&operation.Request))
	pending := object(operation.PendingDeployment)
	continued := false
	switch {
	case operation.NodeWorkloadID == nil:
	case apiwrite.Int(pending.Get("revision_id")) != 0: // It replaces the rest of this rollout.
		if err := models.Update(u.Ctx, operation, apiwrite.M("pending_deployment", nil)); err != nil {
			return err
		}
		revision := apiwrite.Int(pending.Get("revision_id"))
		next := request{workload: *operation.NodeWorkloadID, revision: &revision, pull: apiwrite.String(pending.Get("pull_policy")),
			group: apiwrite.String(pending.Get("notification_group")), only: readSpots(pending), follows: true}
		if pending.Get("requested_by") != nil { // The root user has the ID 0.
			user := apiwrite.Int(pending.Get("requested_by"))
			next.requester = &user
		}
		if _, err := startNext(u, operation, next); err != nil {
			return err
		}
	case len(left) > 0 && to == clusternode.Succeeded && operation.NodeWorkloadRevisionID != nil:
		values := object(&operation.Request)
		if continued, err = startNext(u, operation, request{
			workload: *operation.NodeWorkloadID, revision: operation.NodeWorkloadRevisionID, requester: operation.RequestedByID,
			pull: apiwrite.String(values.Get("pull_policy")), image: imageInfo{digest: apiwrite.String(values.Get("image_digest"))},
			group: text(operation.NotificationGroup), only: left, follows: true,
		}); err != nil {
			return err
		}
	case len(left) > 0:
		kept, err := keepText(u.Ctx, left)
		if err != nil {
			return err
		}
		if err := models.Update(u.Ctx, operation, apiwrite.M("error", strings.TrimSpace(text(operation.Error)+kept))); err != nil {
			return err
		}
	}
	if !continued {
		notifyEnd(u, operation)
	}
	if operation.NodeWorkloadID != nil {
		return ContinueStack(u, *operation.NodeWorkloadID)
	}
	return nil
}

// startNext starts a deployment that no user waits for. A refusal becomes a failed deployment, so that the list tells why it did not
// start. It returns true when the notification group of next goes on or has its end there.
func startNext(u *apiwrite.Unit, operation *models.NodeOperation, next request) (bool, error) {
	var deployment *Deployment
	err := u.Savepoint(func() (err error) {
		deployment, err = queueDeployment(u, u.Crypt, next)
		return err
	})
	refusal, ok := refused(err)
	if !ok {
		return err == nil && deployment != nil && (deployment.Queued || text(deployment.Operation.NotificationGroup) == next.group), err
	}
	exists, err := models.Exists[models.NodeWorkloadRevision](u.Ctx, "id=$1", *next.revision)
	if err != nil || !exists {
		return false, err
	}
	at, left := spot{operation.NodeID, operationInstance(operation)}, next.only
	if len(left) > 0 {
		at, left = left[0], left[1:]
	}
	kept, err := keepText(u.Ctx, left)
	if err != nil {
		return false, err
	}
	group := cmp.Or(next.group, uuid.New().String())
	failed, _, err := clusternode.CreateOperation(u.Ctx, clusternode.Operation{
		Node: at.node, Workload: operation.NodeWorkloadID, Revision: next.revision, Requester: next.requester, Command: deployCommand,
		Key: fmt.Sprintf("deploy:pending:%s", operation.UUID), Request: apiwrite.M("pull_policy", next.pull, "instance", at.instance), Group: &group,
	})
	if err != nil {
		return false, err
	}
	message := clusternode.Limit("The queued deployment did not start: "+refusal.Message+kept, 2000)
	if failed, err = clusternode.Transition(u, failed.ID, clusternode.Failed, apiwrite.M("error", message)); err != nil {
		return false, err
	}
	notifyEnd(u, failed)
	return true, nil
}

// IsDeployment selects the operations "o" that have a row in the deployment history. The steps of a move belong to the row of the move.
const IsDeployment = `o.command_type IN ('workload.deploy.v1','workload.move.v1') AND COALESCE(o.request->>'part_of_move','') NOT IN ('true','1')`
