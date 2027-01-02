package projectconfig

import (
	"context"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

const stuckAfter = 15 * time.Minute

// ReleaseStuck is project-config:release-stuck. It fails revisions whose apply did not finish, applies planned revisions
// whose job was lost, and plans pushes whose webhook request ended early.
func ReleaseStuck(ctx context.Context, write *apiwrite.Service, now time.Time) error {
	before := now.UTC().Add(-stuckAfter)
	if err := releaseEach(ctx, write, "status='applying' AND started_at < $1", before, func(u *apiwrite.Unit, revision *models.EnvironmentConfigRevision) error {
		link, err := RevisionLink(u, revision)
		if err != nil {
			return err
		}
		return link.Fail(u, revision, "Apply did not finish.")
	}); err != nil {
		return err
	}
	// The apply claims each revision one time, so a second job is safe.
	const planned = "status='planned' AND updated_at < $1 AND EXISTS (SELECT 1 FROM environment_config_links l WHERE l.id=link_id AND l.suspended_at IS NULL)"
	if err := releaseEach(ctx, write, planned, before, func(u *apiwrite.Unit, revision *models.EnvironmentConfigRevision) error {
		QueueApply(u, revision)
		return nil
	}); err != nil {
		return err
	}
	return releaseEach(ctx, write, "pending_pushed_at < $1", now.UTC().Add(-2*time.Minute), planLostPush)
}

// releaseEach runs a function for each row that matches, in a transaction of its own.
func releaseEach[T models.Model](ctx context.Context, write *apiwrite.Service, where sqltext.SQL, before time.Time, run func(*apiwrite.Unit, *T) error) error {
	limit := before.Format(time.DateTime)
	var ids []int64
	if err := write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		ids, err = models.Pluck[T, int64](u.Ctx, "id", "id", where, limit)
		return err
	}); err != nil {
		return err
	}
	for _, id := range ids {
		if err := write.InTx(ctx, func(u *apiwrite.Unit) error {
			// Load locks the row. Another process can have changed it since the list.
			row, err := models.Load[T](u.Ctx, "id=$2 AND "+where, limit, id)
			if err != nil || row == nil {
				return err
			}
			return run(u, row)
		}); err != nil {
			return err
		}
	}
	return nil
}

// planLostPush is ConfigPushRouter::dispatchPlan().
func planLostPush(u *apiwrite.Unit, link *models.EnvironmentConfigLink) error {
	held := []any{}
	switch values := link.PendingHeldDeployments.Decode().(type) {
	case []any:
		held = values
	case *apiwrite.Map:
		for _, key := range values.Keys() {
			held = append(held, values.Get(key))
		}
	}
	if err := models.Update(u.Ctx, link, apiwrite.M("pending_pushed_at", nil)); err != nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\PlanEnvironmentConfigJob`, Args: handoff.Args{
		"link": handoff.Model("EnvironmentConfigLink", link.ID), "trigger": "push", "commit": phpvalue.Nullable(link.PendingCommitSha), "heldApplicationUuids": held,
	}})
	return nil
}
