package clusternode

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"app/internal/apiwrite"
	"app/models"
)

// The states of a node_operations row.
const (
	Queued     = "queued"
	Dispatched = "dispatched"
	Running    = "running"
	Verifying  = "verifying"
	Succeeded  = "succeeded"
	Failed     = "failed"
	TimedOut   = "timed_out"
	Uncertain  = "uncertain" // Sentinel may have run the command. Its state on the Node decides.
	Cancelled  = "cancelled"
)

var transitions = map[string][]string{
	Queued:     {Dispatched, Failed, Cancelled},
	Dispatched: {Running, Succeeded, Failed, TimedOut, Uncertain, Cancelled},
	Running:    {Verifying, Failed, TimedOut, Uncertain, Cancelled},
	Verifying:  {Succeeded, Failed, TimedOut, Uncertain, Cancelled},
	Uncertain:  {Dispatched, Succeeded, Failed, TimedOut, Cancelled},
}

// Active are the states of an operation that Coolify still waits for.
var Active = []string{Queued, Dispatched, Running, Verifying}

func Final(status string) bool { return len(transitions[status]) == 0 }

// ErrTransition means that the operation has another state than the caller thinks, for example because a user cancelled it.
var ErrTransition = errors.New("the operation cannot change to this state")

type Operation struct {
	Node                          int64
	Workload, Revision, Requester *int64
	Command                       string
	Key                           string // Unique for the Node. The same key gives the same operation again.
	Request                       *apiwrite.Map
	Group                         *string // notification_group
}

// CreateOperation stores a queued operation, or returns the one with the same key. created tells which.
func CreateOperation(ctx context.Context, o Operation) (operation *models.NodeOperation, created bool, err error) {
	// The lock on the Node makes two callers with one key wait for each other.
	node, err := models.Lock[models.Node](ctx, o.Node)
	if err != nil {
		return nil, false, err
	}
	if node == nil {
		return nil, false, errors.New("the server no longer exists")
	}
	if operation, err = models.Load[models.NodeOperation](ctx, "node_id=$1 AND idempotency_key=$2", o.Node, o.Key); err != nil || operation != nil {
		return operation, false, err
	}
	request := o.Request
	if request == nil {
		request = apiwrite.M()
	}
	operation, err = models.Create[models.NodeOperation](ctx, apiwrite.M(
		"node_id", o.Node, "node_workload_id", o.Workload, "node_workload_revision_id", o.Revision, "requested_by_id", o.Requester,
		"command_type", o.Command, "idempotency_key", o.Key, "status", Queued, "attempt_count", int64(0), "request", request, "notification_group", o.Group,
	))
	return operation, err == nil, err
}

// Transition changes the state under a row lock, with the times that belong to it, and other columns such as "result" or "error".
// It returns ErrTransition, and changes nothing, when the stored state does not allow it.
func Transition(u *apiwrite.Unit, id int64, to string, columns *apiwrite.Map) (*models.NodeOperation, error) {
	operation, err := models.Lock[models.NodeOperation](u.Ctx, id)
	if err != nil {
		return nil, err
	}
	if operation == nil {
		return nil, fmt.Errorf("%w: it no longer exists", ErrTransition)
	}
	if !slices.Contains(transitions[operation.Status], to) {
		return operation, fmt.Errorf("%w: %s to %s", ErrTransition, operation.Status, to)
	}
	now := u.Now()
	changes := apiwrite.M("status", to)
	switch {
	case to == Dispatched:
		changes.Set("attempt_count", operation.AttemptCount+1)
		changes.Set("dispatched_at", now)
		changes.Set("error", nil)
	case to == Running && operation.StartedAt == nil:
		changes.Set("started_at", now)
	case Final(to):
		changes.Set("completed_at", now)
		if to == Succeeded {
			changes.Set("error", nil)
		}
	}
	copyInto(changes, columns)
	return operation, models.Update(u.Ctx, operation, changes)
}
