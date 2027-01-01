package nodes

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/workload"
)

func init() {
	live.Register("SyncNodeWorkloadSetJob", syncSet, live.Options{Tries: 1, Timeout: 9 * time.Minute, Unique: &live.Unique{ID: setKey, For: time.Minute}})
}

// setKey lets a run after a new connection start while one for a heartbeat waits.
func setKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args struct {
		nodeArgs
		Reconnected bool `json:"reconnected"`
	}
	err := json.Unmarshal(raw, &args)
	key := strconv.FormatInt(args.NodeID, 10)
	if args.Reconnected {
		key += ":connected"
	}
	return key, err
}

func syncSet(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		nodeArgs
		Incomplete bool `json:"incomplete"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return workload.SyncSet(ctx, d.Write, clusternode.Link(), args.NodeID, args.Incomplete)
}
