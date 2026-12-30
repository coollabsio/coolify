package nodes

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
)

// InUse is for the routes of clusters. They do not exist while Nodes are off in Settings > Advanced and no Node exists. With Nodes that
// exist they stay, so that their owners can still use them.
func InUse(handler apiwrite.Handler) apiwrite.Handler { return when(nodelink.InUse, handler) }

// Enabled is for the routes that add something to a cluster. They need Nodes to be on.
func Enabled(handler apiwrite.Handler) apiwrite.Handler { return when(clusternode.Enabled, handler) }

func when(allowed func(ctx context.Context) (bool, error), handler apiwrite.Handler) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		if ok, err := allowed(c.Ctx); err != nil {
			return nil, err
		} else if !ok {
			return nil, apiwrite.FailMessage(404, "Not found.")
		}
		return handler(c)
	}
}
