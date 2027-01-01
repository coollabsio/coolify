package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/nodelink"
	"app/internal/nodetrust"
	"app/models"
)

func init() {
	live.Register("DistributeFluxTrustBundleJob", distributeTrustBundle, live.Options{
		Tries: 1, Timeout: 60 * time.Second,
		Unique: &live.Unique{ID: trustBundleKey, For: 2 * time.Minute},
	})
}

type trustBundleArgs struct {
	NodeID *int64 `json:"nodeId"`
}

// trustBundleKey is DistributeFluxTrustBundleJob::uniqueId().
func trustBundleKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args trustBundleArgs
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", err
		}
	}
	if args.NodeID == nil {
		return "all", nil
	}
	return strconv.FormatInt(*args.NodeID, 10), nil
}

// distributeTrustBundle is DistributeFluxTrustBundleJob::handle(): one Node, or every Node that is behind.
func distributeTrustBundle(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	used, err := nodelink.InUse(d.Write.Context(ctx))
	if err != nil || !used {
		return err
	}
	var args trustBundleArgs
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return err
		}
	}
	if args.NodeID != nil {
		var node *models.Node
		if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			var err error
			node, err = models.Find[models.Node](u.Ctx, *args.NodeID)
			return err
		}); err != nil {
			return err
		}
		if node == nil {
			return nil
		}
		_, err = nodetrust.Distribute(ctx, d.Write, node)
		return err
	}

	version, err := nodetrust.CurrentVersion(ctx, d.Write)
	if err != nil {
		return err
	}
	var last int64
	first := true
	for {
		condition := "(flux_trust_bundle_version IS NULL OR flux_trust_bundle_version < $1)"
		queryArgs := []any{version}
		if !first {
			condition += " AND id > $2"
			queryArgs = append(queryArgs, last)
		}
		nodes, err := models.List[models.Node](d.Write.Context(ctx), "id LIMIT 500", condition, queryArgs...)
		if err != nil {
			return err
		}
		if len(nodes) == 0 {
			return nil
		}
		last = nodes[len(nodes)-1].ID
		first = false
		ids := make([]int64, 0, len(nodes))
		for _, node := range nodes {
			if node.IsReachable {
				ids = append(ids, node.ID)
			}
		}
		if len(ids) > 0 {
			if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
				for _, id := range ids {
					nodeID := id
					u.Dispatch(nodetrust.DistributeJob(&nodeID))
				}
				return nil
			}); err != nil {
				return err
			}
		}
		if len(nodes) < 500 {
			return nil
		}
	}
}
