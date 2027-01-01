package workload

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/models"
)

// staleAfter is longer than the pull of a large image and the wait for its health check.
const staleAfter = 20 * time.Minute

// RecoverStale ends the deployments and the other actions that got no news for a long time. It first asks Sentinel for the last status
// of each one, so an operation whose event got lost gets its real end.
func RecoverStale(ctx context.Context, s *apiwrite.Service, link nodelink.Link) error {
	operations, err := staleOperations(ctx, s)
	if err != nil {
		return err
	}
	// A pre-deployment command of up to one hour runs without news.
	cache, err := s.Cache()
	if err != nil {
		return err
	}
	idle := operations[:0]
	for _, operation := range operations {
		_, busy, err := cache.Get(ctx, fmt.Sprintf("node-operation-busy:%d", operation.ID))
		if err != nil {
			return err
		}
		if !busy {
			idle = append(idle, operation)
		}
	}
	operations = idle
	asked := map[int64]bool{}
	var failed []error
	for _, operation := range operations {
		if operation.Status == clusternode.Queued {
			failed = append(failed, end(ctx, s, link, operation.NodeID, operation.ID, clusternode.Cancelled, "The operation did not start in time. Try again."))
			continue
		}
		if !asked[operation.NodeID] {
			asked[operation.NodeID] = true
			if err := SyncSet(ctx, s, link, operation.NodeID, false); err != nil {
				log.Printf("workload: cannot read the workloads of server %d: %v", operation.NodeID, err)
			}
		}
	}
	if len(asked) == 0 {
		return errors.Join(failed...)
	}
	if operations, err = staleOperations(ctx, s); err != nil {
		return errors.Join(append(failed, err)...)
	}
	for _, operation := range operations {
		if operation.Status == clusternode.Queued || !asked[operation.NodeID] {
			continue
		}
		reason := "The operation did not finish in 20 minutes, and Sentinel reported no end. Check the server and the logs of the container, then try again."
		if operation.Status == clusternode.Uncertain || operation.Status == clusternode.Dispatched {
			reason = "The operation did not start on the server in 20 minutes. Check that the server is online and try again."
		}
		failed = append(failed, end(ctx, s, link, operation.NodeID, operation.ID, clusternode.TimedOut, reason))
	}
	return errors.Join(failed...)
}

func staleOperations(ctx context.Context, s *apiwrite.Service) (operations []*models.NodeOperation, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		operations, err = models.List[models.NodeOperation](u.Ctx, "id", "command_type IN ($1,$2) AND status IN ('queued','dispatched','running','verifying','uncertain') AND updated_at<$3",
			deployCommand, lifecycleCommand, u.Now().Add(-staleAfter))
		return err
	})
	return operations, err
}
