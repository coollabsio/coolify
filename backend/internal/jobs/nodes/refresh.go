// Package nodes has the jobs for the servers of a cluster.
package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodeadmin"
	"app/internal/nodelink"
	"app/models"
)

type nodeArgs struct {
	NodeID int64 `json:"nodeId"`
}

func nodeKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args nodeArgs
	err := json.Unmarshal(raw, &args)
	return strconv.FormatInt(args.NodeID, 10), err
}

func init() {
	live.Register("RefreshConnectedNodesJob", refreshConnected, live.Options{Tries: 1, Timeout: time.Minute, Unique: &live.Unique{For: 2 * time.Minute}})
	live.Register("RefreshNodeInformationJob", refreshInformation, live.Options{Tries: 1, Timeout: 30 * time.Second, Unique: &live.Unique{ID: nodeKey, For: 2 * time.Minute}})
}

// refreshConnected spreads the reads of all connected Nodes over the next minute.
func refreshConnected(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		nodes, err := models.Pluck[models.Node, int64](u.Ctx, "id", "id", "is_usable AND is_reachable")
		if err != nil {
			return err
		}
		for _, id := range nodes {
			delay := rand.N(time.Minute).Truncate(time.Second)
			containers := clusternode.ContainersJob(id, false)
			containers.Delay = delay
			u.Dispatch(containers)
			u.Dispatch(handoff.Job{Class: `App\Jobs\RefreshNodeInformationJob`, Args: handoff.Args{"nodeId": id}, Delay: delay})
		}
		return nil
	})
}

func refreshInformation(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	node, err := connected(ctx, d, raw)
	if err != nil || node == nil {
		return err
	}
	if err := clusternode.RefreshInformation(ctx, d.Write, clusternode.Link(), node); err != nil {
		return unlessOffline(err)
	}
	_, err = nodeadmin.StartImageCleanupWhenAboveThreshold(ctx, d.Write, node.ID)
	return err
}

// connected returns the Node of the job, or nil when there is nothing to read from it.
func connected(ctx context.Context, d *live.Deps, raw json.RawMessage) (node *models.Node, err error) {
	var args nodeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err = models.First[models.Node](u.Ctx, "", "id=$1 AND is_usable AND is_reachable", args.NodeID)
		return err
	})
	return node, err
}

// unlessOffline hides the error of a Node that went offline. The next scheduled run reads it again.
func unlessOffline(err error) error {
	if errors.Is(err, nodelink.ErrOffline) || errors.Is(err, nodelink.ErrOutcomeUnknown) {
		return nil
	}
	return err
}
