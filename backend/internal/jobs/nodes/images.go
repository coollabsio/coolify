package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodeadmin"
	"app/internal/schedule"
	"app/models"
)

const (
	imageCleanupWaitSeconds = 30
	imageCleanupRetry       = 2 * time.Hour
	imageCleanupStopped     = "The image cleanup stopped before completion, or a build or a deploy ran on the server for more than 2 hours."
)

type imageCleanupArgs struct {
	OperationID    *int64  `json:"operationId"`
	OccurrenceUUID *string `json:"occurrenceUuid"`
	NodeID         *int64  `json:"nodeId"`
}

func init() {
	live.Register("CleanupNodeImagesJob", cleanupNodeImages, live.Options{
		Timeout: 700 * time.Second, RetryUntil: imageCleanupRetry, Failed: cleanupNodeImagesFailed,
	})
}

func cleanupNodeImages(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args imageCleanupArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	deliveries := schedule.Deliveries{Deps: d}
	token := live.ID(ctx)
	if token == "" && args.OccurrenceUUID != nil {
		token = *args.OccurrenceUUID
	}
	if args.OccurrenceUUID != nil {
		claimed, err := deliveries.Claim(ctx, *args.OccurrenceUUID, token)
		if err != nil || !claimed {
			return err
		}
	}
	operation, err := cleanupImagesOperation(ctx, d, args)
	if err != nil {
		return err
	}
	if operation == nil {
		if args.OccurrenceUUID != nil {
			return deliveries.Fail(ctx, *args.OccurrenceUUID, token)
		}
		return nil
	}
	finished, err := nodeadmin.RunImageCleanup(ctx, d.Write, clusternode.Link(), operation)
	if err != nil {
		return err
	}
	if finished == nil {
		return live.Release(imageCleanupWaitSeconds * time.Second)
	}
	if args.OccurrenceUUID != nil {
		if finished.Status == clusternode.Succeeded {
			return deliveries.Complete(ctx, *args.OccurrenceUUID, token)
		}
		return deliveries.Fail(ctx, *args.OccurrenceUUID, token)
	}
	return nil
}

func cleanupImagesOperation(ctx context.Context, d *live.Deps, args imageCleanupArgs) (operation *models.NodeOperation, err error) {
	if args.OperationID != nil {
		err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			var err error
			operation, err = models.First[models.NodeOperation](u.Ctx, "", "id=$1", *args.OperationID)
			return err
		})
		return operation, err
	}
	if args.NodeID == nil {
		return nil, nil
	}
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.First[models.Node](u.Ctx, "", "id=$1 AND is_usable", *args.NodeID)
		if err != nil || node == nil {
			return err
		}
		supported, known := clusternode.Supports(node, nodeadmin.ImageCleanupCommand)
		if !known || !supported {
			return nil
		}
		operation, _, err = nodeadmin.QueueImageCleanup(u, node, nil, "schedule")
		return err
	})
	return operation, err
}

func cleanupNodeImagesFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	var args imageCleanupArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		var operation *models.NodeOperation
		var err error
		if args.OperationID != nil {
			operation, err = models.First[models.NodeOperation](u.Ctx, "", "id=$1", *args.OperationID)
		} else if args.NodeID != nil {
			operation, err = models.First[models.NodeOperation](u.Ctx, "id DESC", "node_id=$1 AND command_type=$2", *args.NodeID, nodeadmin.ImageCleanupCommand)
		}
		if err != nil || operation == nil || clusternode.Final(operation.Status) {
			return err
		}
		_, err = clusternode.Transition(u, operation.ID, clusternode.Failed, apiwrite.M("error", imageCleanupStopped))
		if errors.Is(err, clusternode.ErrTransition) {
			return nil
		}
		return err
	})
	if args.OccurrenceUUID != nil {
		token := live.ID(ctx)
		if token == "" {
			token = *args.OccurrenceUUID
		}
		deliveryErr := (schedule.Deliveries{Deps: d}).Fail(ctx, *args.OccurrenceUUID, token)
		err = errors.Join(err, deliveryErr)
	}
	return err
}
