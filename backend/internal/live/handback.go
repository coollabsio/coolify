package live

import (
	"context"
	"log"
	"slices"
	"time"

	"app/internal/handoff"
)

// handBackAfter is how long no other worker must run before PHP gets its jobs. A worker that restarts, or that comes back
// after Redis was away, reports again within this time. Tests shorten it.
var handBackAfter = 2 * reportEvery

// Return gives the jobs of the Go queues to PHP while no Go worker runs. All nodes share these queues, so the state of
// the other nodes decides who owns the waiting jobs:
//
//	running           That node does. Return takes nothing.
//	paused, stopping  PHP does, because that node starts no other job. It keeps the jobs that it runs now.
//	no report         PHP does. A crashed node is gone after 45 seconds, and the lease of its last jobs after 60.
//
// Several processes can do this at the same time, because each job is reserved by one of them. On Coolify Cloud the
// other node can stop at any time, so Return works until ctx ends. A self-hosted instance has one node, and there Return
// ends when no job and no other worker is left.
func (w *Worker) Return(ctx context.Context) error {
	var end func() // Ends the hand-back that runs now.
	defer func() {
		if end != nil {
			end()
		}
	}()
	var alone time.Time // Since when no worker runs.
	for ; ctx.Err() == nil; pause(ctx, 2*time.Second) {
		status, err := Status(ctx, w.Queue)
		if err != nil {
			if ctx.Err() == nil {
				log.Print("live: cannot read the Go workers and queues, trying again")
			}
			alone = time.Time{}
			continue
		}
		if slices.ContainsFunc(status.Nodes, func(n Node) bool { return n.State == StateRunning }) {
			alone = time.Time{}
			if end != nil {
				log.Print("live: a Go worker runs, so it gets the jobs")
				end()
				end = nil
			}
			continue
		}
		left := int64(0) // Also the delayed jobs, and the ones that still run or wait for the lease of a crashed worker.
		for _, queue := range status.Queues {
			left += queue.Waiting + queue.Delayed + queue.Running
		}
		if alone.IsZero() {
			alone = time.Now()
		}
		switch {
		case left == 0 && len(status.Nodes) == 0 && !w.Instance.Cloud:
			return nil
		case left == 0 && end != nil:
			end()
			end = nil
		case left > 0 && end == nil && time.Since(alone) >= handBackAfter:
			log.Printf("live: giving %d jobs to PHP", left)
			end = w.handBack(ctx)
		}
	}
	return nil
}

// handBack starts a worker for all queues that gives each job to PHP when it is due. It does not report itself as a node.
func (w *Worker) handBack(ctx context.Context) (end func()) {
	ctx, stop := context.WithCancel(ctx)
	back := &Worker{Deps: w.Deps, Pools: []Pool{{Name: "hand-back", Queues: handoff.Queues, Slots: 4}}, Grace: w.Grace, Debug: w.Debug, HandBack: true}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		back.Run(ctx)
	}()
	return func() {
		stop()
		<-ended
	}
}
