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
	live.Register("RefreshNodeContainersJob", refreshContainers, live.Options{
		Tries: 20, MaxExceptions: 1, Timeout: 30 * time.Second,
		Unique:  &live.Unique{ID: containersKey, UntilProcessing: true},
		Overlap: &live.Overlap{Key: containersOverlap, Release: true, ReleaseAfter: 2 * time.Second, ExpireAfter: time.Minute},
	})
}

// containersKey keeps a run for an event apart, so it does not wait behind the delayed one of each minute.
func containersKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args struct {
		nodeArgs
		Event bool `json:"forStatusEvent"`
	}
	err := json.Unmarshal(raw, &args)
	key := strconv.FormatInt(args.NodeID, 10)
	if args.Event {
		key += ":status-event"
	}
	return key, err
}

func containersOverlap(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
	key, err := nodeKey(ctx, d, raw)
	return "refresh-node-containers-" + key, err
}

func refreshContainers(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	node, err := connected(ctx, d, raw)
	if err != nil || node == nil {
		return err
	}
	return unlessOffline(workload.RefreshContainers(ctx, d.Write, clusternode.Link(), node))
}
