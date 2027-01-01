// Package nodefailover moves the workloads without volume data off a Node that stays offline the way
// decision 0039 describes: a witness check with peer WireGuard handshakes, then recovery moves with
// the limits of the decision. Automatic failover is off while Enabled is false.
package nodefailover

import (
	"context"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/models"
)

// Enabled is FailOverNode::ENABLED. Automatic failover does not start while it is false.
const Enabled = false

// The values of nodes.failover_state.
const (
	StateWitnessed = "witnessed"
	StateRunning   = "running"
	StateDone      = "done"
)

const (
	// WitnessWindow is how long a WireGuard handshake proves that the Node is alive.
	WitnessWindow = 180 * time.Second
	// WitnessRecheck is the wait before a witnessed Node is checked again.
	WitnessRecheck = 60 * time.Second
	// Concurrency is the most moves and rebuilds of one failover at the same time.
	Concurrency = 5
	// Poll is the wait before the job looks at its moves again.
	Poll = 15 * time.Second
	// RunLimit is the longest a failover run lasts (FailOverNodeJob::retryUntil()).
	RunLimit = 10800 * time.Second
)

// IsDue is FailOverNode::isDue(): the cheap check before the health job queues a failover run.
func IsDue(ctx context.Context, s *apiwrite.Service, nodeID int64) (bool, error) {
	if !Enabled {
		return false, nil
	}
	ctx = s.Context(ctx)
	node, err := models.First[models.Node](ctx, "", "id=$1", nodeID)
	if err != nil || node == nil {
		return false, err
	}
	return isDue(ctx, s, node)
}

// EnqueueIfDue is the call that NotifyNodeHealthJob makes after it checked the reachability of a
// Node: when IsDue is true, it pushes FailOverNodeJob.
func EnqueueIfDue(ctx context.Context, d *live.Deps, nodeID int64) error {
	if !Enabled {
		return nil
	}
	due, err := IsDue(ctx, d.Write, nodeID)
	if err != nil || !due {
		return err
	}
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\FailOverNodeJob`, Args: handoff.Args{"nodeId": nodeID}})
}

// Run is FailOverNode::handle(): it returns the seconds after which the job runs the next step, or 0
// when the failover ended or did not start.
func Run(ctx context.Context, d *live.Deps, nodeID int64) (int, error) {
	return run(d.Write.Context(ctx), d, nodeID)
}

// MoveAfterBuild is FailOverNode::moveAfterBuild(): starts the recovery move of a workload whose
// rebuild for the failover ended. The caller passes the succeeded build of the rebuild.
func MoveAfterBuild(ctx context.Context, s *apiwrite.Service, build *models.NodeBuild) error {
	return moveAfterBuild(s.Context(ctx), s, build)
}
