package projectconfig

import (
	"context"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
)

const stuckAfter = 15 * time.Minute

// ReleaseStuck is project-config:release-stuck. It fails revisions whose apply did not finish, applies planned revisions
// whose job was lost, and plans pushes whose webhook request ended early.
func ReleaseStuck(ctx context.Context, write *apiwrite.Service, now time.Time) error {
	before := now.UTC().Add(-stuckAfter).Format("2006-01-02 15:04:05")
	for _, step := range []struct {
		kind, where string
		before      string
		run         func(u *apiwrite.Unit, rec *apiwrite.Record) error
	}{
		{revisionKind, "status='applying' AND started_at < $1", before, func(u *apiwrite.Unit, revision *apiwrite.Record) error {
			link, err := RevisionLink(u, revision)
			if err != nil {
				return err
			}
			return link.Fail(u, revision, "Apply did not finish.")
		}},
		// The apply claims each revision one time, so a second job is safe.
		{revisionKind, "status='planned' AND updated_at < $1 AND EXISTS (SELECT 1 FROM environment_config_links l WHERE l.id=link_id AND l.suspended_at IS NULL)", before,
			func(u *apiwrite.Unit, revision *apiwrite.Record) error {
				QueueApply(u, revision)
				return nil
			}},
		{linkKind, "pending_pushed_at < $1", now.UTC().Add(-2 * time.Minute).Format("2006-01-02 15:04:05"), planLostPush},
	} {
		var list []*apiwrite.Record
		if err := write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
			list, err = u.List(step.kind, "id", step.where, step.before)
			return err
		}); err != nil {
			return err
		}
		for _, found := range list {
			if err := write.InTx(ctx, func(u *apiwrite.Unit) error {
				// Load locks the row. Another process can have changed it since the list.
				rec, err := u.Load(step.kind, "id=$2 AND "+step.where, step.before, found.ID())
				if err != nil || rec == nil {
					return err
				}
				return step.run(u, rec)
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// planLostPush is ConfigPushRouter::dispatchPlan().
func planLostPush(u *apiwrite.Unit, link *apiwrite.Record) error {
	held, _ := link.Get("pending_held_deployments").([]any)
	if values, ok := link.Get("pending_held_deployments").(*apiwrite.Map); ok {
		for _, key := range values.Keys() {
			held = append(held, values.Get(key))
		}
	}
	if held == nil {
		held = []any{}
	}
	if err := link.Set("pending_pushed_at", nil); err != nil {
		return err
	}
	if err := u.Save(link); err != nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\PlanEnvironmentConfigJob`, Args: handoff.Args{
		"link": handoff.Model("EnvironmentConfigLink", link.ID()), "trigger": "push", "commit": link.Raw("pending_commit_sha"), "heldApplicationUuids": held,
	}})
	return nil
}
