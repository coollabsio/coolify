package nodes

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/clustermove"
	"app/internal/live"
)

func init() {
	live.Register("MoveV4ResourceToClusterJob", moveV4Resource, live.Options{
		Tries: 1, Timeout: 4 * time.Hour, Failed: moveV4Failed,
	})
	live.Register("PurgeMovedV4ResourcesJob", purgeMovedV4, live.Options{
		Tries: 1, Timeout: 30 * time.Minute,
	})
}

type moveV4Args struct {
	MoveID int64 `json:"moveId"`
}

func moveV4Resource(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args moveV4Args
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return clustermove.RunMoveJob(ctx, d, args.MoveID)
}

func moveV4Failed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	var args moveV4Args
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return clustermove.MoveJobFailed(ctx, d, args.MoveID, cause)
}

func purgeMovedV4(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return clustermove.PurgeMoved(ctx, d)
}
