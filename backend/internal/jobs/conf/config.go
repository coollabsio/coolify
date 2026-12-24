package conf

import (
	"context"
	"encoding/json"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/projectconfig"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

func init() {
	live.Register("PlanEnvironmentConfigJob", planEnvironment, live.Options{Tries: 1, Timeout: 5 * time.Minute, DeleteWhenMissingModels: true})
	live.Register("ApplyEnvironmentConfigJob", applyEnvironment, live.Options{Tries: 1, Timeout: 10 * time.Minute, DeleteWhenMissingModels: true})
	live.Register("CommentConfigPlanJob", commentPlan, live.Options{Tries: 1, Timeout: 5 * time.Minute})
}

func withLink(ctx context.Context, d *live.Deps, link handoff.ModelRef, run func(*apiwrite.Unit) error) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if found, err := u.Exists("environment_config_links WHERE id=$1", link.ID); err != nil {
			return err
		} else if !found {
			return live.ErrMissingModel
		}
		return run(u)
	})
}

func planEnvironment(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Link                 handoff.ModelRef
		Trigger              string
		Commit               *string
		HeldApplicationUuids []string
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return withLink(ctx, d, args.Link, func(u *apiwrite.Unit) error {
		return projectconfig.PlanPush(u, args.Link.ID, projectconfig.Push{Trigger: args.Trigger, Commit: args.Commit, Held: args.HeldApplicationUuids})
	})
}

func commentPlan(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Link          handoff.ModelRef
		PullRequestID int64
		HeadSha       string
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return withLink(ctx, d, args.Link, func(u *apiwrite.Unit) error {
		return projectconfig.CommentPlan(u, args.Link.ID, args.PullRequestID, args.HeadSha)
	})
}

func applyEnvironment(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ Revision handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	stops := stopping.Deps{Env: &serverstate.Env{
		DB: d.DB, Remote: d.Remote, Queue: d.Queue, Write: d.Write, Now: d.Now, Cloud: d.Instance.Cloud,
		Cache: remote.RedisCache{Values: d.Redis, Prefix: d.CachePrefix},
	}}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if found, err := u.Exists("environment_config_revisions WHERE id=$1", args.Revision.ID); err != nil {
			return err
		} else if !found {
			return live.ErrMissingModel
		}
		return projectconfig.Apply(u, stops, args.Revision.ID)
	})
}
