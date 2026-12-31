package nodes

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodeadmin"
	"app/models"
)

type clusterSentinelArgs struct {
	ClusterID int64  `json:"clusterId"`
	UserID    *int64 `json:"userId"`
}

func init() {
	live.Register("UpgradeNodeSentinelJob", upgradeNodeSentinel, live.Options{
		Tries: 1, Timeout: 1080 * time.Second, Failed: upgradeNodeSentinelFailed,
	})
	live.Register("UpgradeClusterSentinelJob", upgradeClusterSentinel, live.Options{
		Tries: 1, Timeout: 21600 * time.Second, Unique: &live.Unique{ID: clusterSentinelKey, For: 21600 * time.Second},
	})
	live.Register("AutoUpgradeSentinelJob", autoUpgradeSentinel, live.Options{
		Tries: 1, Timeout: 300 * time.Second, Unique: &live.Unique{},
	})
}

func upgradeNodeSentinel(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args operationArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodeadmin.Upgrade(ctx, d.Write, clusternode.Link(), args.OperationID)
}

func upgradeNodeSentinelFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	var args operationArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodeadmin.UpgradeNodeFailed(ctx, d.Write, args.OperationID)
}

func clusterSentinelKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args struct {
		ClusterID int64 `json:"clusterId"`
	}
	err := json.Unmarshal(raw, &args)
	return strconv.FormatInt(args.ClusterID, 10), err
}

func upgradeClusterSentinel(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args clusterSentinelArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodeadmin.UpgradeCluster(ctx, d.Write, clusternode.Link(), args.ClusterID, args.UserID)
}

func autoUpgradeSentinel(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		release, err := nodeadmin.LatestRelease(u.Ctx)
		if err != nil || release == nil {
			return err
		}
		clusters, err := models.List[models.NodeCluster](u.Ctx, "id", "true")
		if err != nil {
			return err
		}
		for _, cluster := range clusters {
			active, err := nodeadmin.ClusterUpgradeIsActive(u.Ctx, cluster.ID)
			if err != nil {
				return err
			}
			if active {
				continue
			}
			failed, err := nodeadmin.ClusterVersionFailedRecently(u.Ctx, cluster.ID, release.Version, d.Now().UTC())
			if err != nil {
				return err
			}
			if failed {
				continue
			}
			nodes, err := nodeadmin.ClusterNodesToUpgrade(u.Ctx, cluster, release)
			if err != nil {
				return err
			}
			if len(nodes) == 0 {
				continue
			}
			u.Dispatch(handoff.Job{Class: `App\Jobs\UpgradeClusterSentinelJob`, Args: handoff.Args{"clusterId": cluster.ID}})
		}
		return nil
	})
}
