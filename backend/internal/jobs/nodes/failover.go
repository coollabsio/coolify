package nodes

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/nodefailover"
	"app/models"
)

type failoverArgs struct {
	NodeID int64 `json:"nodeId"`
}

func init() {
	live.Register("FailOverNodeJob", failoverJob, live.Options{
		Timeout: 5 * time.Minute, RetryUntil: nodefailover.RunLimit,
		Unique: &live.Unique{ID: failoverKey, For: nodefailover.RunLimit}, Failed: failoverFailed,
	})
}

func failoverKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args failoverArgs
	err := json.Unmarshal(raw, &args)
	return strconv.FormatInt(args.NodeID, 10), err
}

// failoverJob runs one step of the automatic failover of an offline Node (decision 0039).
func failoverJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args failoverArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	delay, err := nodefailover.Run(ctx, d, args.NodeID)
	if err != nil {
		return err
	}
	if delay > 0 {
		return live.Release(time.Duration(delay) * time.Second)
	}
	return nil
}

// failoverFailed must not leave failover_state as running, or the next outage skips the witness and the delay.
func failoverFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	var args failoverArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.Lock[models.Node](u.Ctx, args.NodeID)
		if err != nil || node == nil || node.FailoverState == nil || *node.FailoverState != nodefailover.StateRunning {
			return err
		}
		return models.UpdateQuietly(u.Ctx, node, apiwrite.M("failover_state", nodefailover.StateDone))
	})
}
