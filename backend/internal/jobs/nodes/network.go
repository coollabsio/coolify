package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/config"
	"app/internal/live"
	"app/internal/nodenetwork"
	"app/internal/remote"
	"app/models"
)

type networkArgs struct {
	ClusterID    int64   `json:"clusterId"`
	NodeIDs      []int64 `json:"nodeIds"` // Empty for all.
	OnlyDueNodes bool    `json:"onlyDueNodes"`
}

func init() {
	// A waiting job reads the newest revision when it starts, so it also does the work of the jobs after it. A stopped worker leaves
	// the job to the next one, which continues the operations.
	live.Register("ReconcileNodeClusterNetworkJob", reconcileNetwork, live.Options{
		Timeout: 15 * time.Minute, RetryUntil: 30 * time.Minute, MaxExceptions: 3, Backoff: []time.Duration{15 * time.Second},
		Unique: &live.Unique{ID: networkKey, For: 30 * time.Minute, UntilProcessing: true}, Failed: networkFailed,
	})
	live.Register("InspectNodeClusterNetworksJob", queueDueNetworks, live.Options{Tries: 1, Timeout: time.Minute, Unique: &live.Unique{For: 2 * time.Minute}})
}

func networkKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args networkArgs
	err := json.Unmarshal(raw, &args)
	slices.Sort(args.NodeIDs)
	return fmt.Sprint(args.ClusterID, args.NodeIDs, args.OnlyDueNodes), err
}

func reconcileNetwork(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args networkArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	if config.Get().Local() {
		if err := writeDevelopmentIngress(ctx, d); err != nil {
			return err
		}
	}
	err := nodenetwork.Run{Cluster: args.ClusterID, Nodes: args.NodeIDs, OnlyDue: args.OnlyDueNodes}.Do(ctx, d.Write, clusternode.Link())
	if errors.Is(err, apiwrite.ErrLockTimeout) {
		return live.Release(15 * time.Second)
	}
	// The Node has its error and the time of its next try.
	if _, ok := errors.AsType[*nodenetwork.NodeError](err); ok {
		return nil
	}
	return err
}

// writeDevelopmentIngress is DevelopmentIngressTarget::write(): scripts/dev forwards ports 80 and 443 of the host to this address. Each
// change of an ingress Node queues the network job.
func writeDevelopmentIngress(ctx context.Context, d *live.Deps) error {
	node, err := models.First[models.Node](d.Write.Context(ctx), "id", "is_ingress AND node_cluster_id IS NOT NULL")
	if err != nil {
		return err
	}
	ip := ""
	if node != nil {
		ip = node.IP
	}
	return os.WriteFile(filepath.Join(remote.ConfigFromEnv().StorageDir, "app/dev-ingress-target"), []byte(ip), 0o644)
}

// networkFailed ends the status of a run for all Nodes. The Nodes without the revision get their next try from the schedule.
func networkFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	var args networkArgs
	if err := json.Unmarshal(raw, &args); err != nil || len(args.NodeIDs) > 0 {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		cluster, err := models.Lock[models.NodeCluster](u.Ctx, args.ClusterID)
		if err != nil || cluster == nil || cluster.NetworkStatus != nodenetwork.Reconciling {
			return err
		}
		return models.UpdateQuietly(u.Ctx, cluster, apiwrite.M("network_status", nodenetwork.Error))
	})
}

// queueDueNetworks gives the Nodes that are behind or failed their next try.
func queueDueNetworks(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return nodenetwork.QueueDue(ctx, d.Write)
}
