package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodebuild"
	"app/internal/nodestack"
)

type buildArgs struct {
	BuildID int64 `json:"buildId"`
}

func init() {
	// One try, because a build that waits for a builder ends its job, and the queue starts it again.
	options := live.Options{Tries: 1, Timeout: nodebuild.MaxTime(), Failed: buildStopped}
	live.Register("DeployDockerfileWorkloadJob", build, options)
	live.Register("DeployRailpackWorkloadJob", build, options)
	live.Register("ProcessNodeBuildQueueJob", processBuildQueue, live.Options{Tries: 1, Timeout: 15 * time.Minute, Unique: &live.Unique{For: 16 * time.Minute, UntilProcessing: true}})
}

func build(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args buildArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodebuild.Run(ctx, d.Write, clusternode.Link(), args.BuildID)
}

func buildStopped(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
	var args buildArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return nodebuild.Stopped(ctx, d.Write, args.BuildID)
}

func processBuildQueue(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return errors.Join(nodebuild.ProcessQueue(ctx, d.Write), nodebuild.StopUnused(ctx, d.Write, clusternode.Link()), nodestack.ContinueAll(ctx, d.Write))
}
