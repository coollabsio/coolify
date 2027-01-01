package nodes

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/noderuntime"
)

type postDeployArgs struct {
	NotificationGroup string `json:"notificationGroup"`
}

func init() {
	live.Register("RunNodePostDeploymentCommandJob", runPostDeploymentCommand, live.Options{
		Tries: 1, Timeout: time.Duration(noderuntime.MaxCommandTimeout+120) * time.Second,
	})
}

// runPostDeploymentCommand is RunNodePostDeploymentCommandJob: the post-deployment command of a cluster application after
// every server of the deploy succeeded (decision 0032).
func runPostDeploymentCommand(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args postDeployArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return noderuntime.PostDeploymentCommand(ctx, d.Write, d.Cache(), clusternode.Link(), args.NotificationGroup)
}
