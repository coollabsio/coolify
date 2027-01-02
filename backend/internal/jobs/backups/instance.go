package backups

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phptime"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/models"
)

const (
	invitationDays  = 3
	retentionClaim  = "backup-retention-enforcement"
	throttleClaim   = "notification-throttle-orphan-cleanup"
	stoppedGrace    = 600
	lostAfter       = 5 * time.Minute
	stoppedReason   = "Deployment failed: the worker that ran it stopped, for example because the Coolify host ran out of memory. Check the free memory and deploy again."
	downloadsPrefix = "coolify-file-downloads/"
)

// The models that a NotificationThrottle can belong to.
var throttled = map[string]sqltext.SQL{
	`App\Models\Server`: "servers", `App\Models\Team`: "teams", `App\Models\ScheduledTask`: "scheduled_tasks",
	`App\Models\ScheduledDatabaseBackup`: "scheduled_database_backups", `App\Models\ScheduledVolumeBackup`: "scheduled_volume_backups",
}

func init() {
	live.Register("DeleteFileDownloadJob", deleteFileDownload)
	live.Register("CleanupInstanceStuffsJob", cleanupInstance, live.Options{
		Timeout: time.Minute, Unique: &live.Unique{For: time.Minute},
		Overlap: &live.Overlap{Key: fixedKey("cleanup-instance-stuffs"), ExpireAfter: time.Minute},
	})
}

func fixedKey(key string) live.KeyFunc {
	return func(context.Context, *live.Deps, json.RawMessage) (string, error) { return key, nil }
}

// deleteFileDownload deletes only below the prefix of the downloads, because the bucket also has the backups of the team.
func deleteFileDownload(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Storage int64 `json:"s3StorageId"`
		Key     string
	}
	if err := json.Unmarshal(raw, &args); err != nil || !strings.HasPrefix(args.Key, downloadsPrefix) {
		return err
	}
	list, err := backupstorage.Load(ctx, d, "id", "id = $1", args.Storage)
	if err != nil || len(list) == 0 {
		return err
	}
	if list[0].Unreadable {
		return errors.New("The payload is invalid.")
	}
	remove := func() error { return list[0].DeleteObjects(ctx, d, []string{args.Key}) }
	if !list[0].IsS3() {
		files, err := list[0].Files(ctx, d)
		if err != nil {
			return err
		}
		defer files.Close()
		remove = func() error { return files.Remove(args.Key) }
	}
	if err := remove(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The disk of PHP does not throw. The lifecycle rule of the bucket deletes the object later.
		log.Printf("backups: cannot delete a file download from storage %d", args.Storage)
	}
	return nil
}

func cleanupInstance(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	steps := []struct {
		name string
		run  func(context.Context, *live.Deps) error
	}{
		{"expire invitations", expireInvitations}, {"expire email changes", expireEmailChanges}, {"enforce backup retention", enforceRetention},
		{"delete orphaned notification throttles", deleteOrphanedThrottles}, {"resend lost deployments", resendLostDeployments},
		{"fail deployments of stopped workers", failStoppedDeployments},
	}
	for _, step := range steps {
		if err := step.run(ctx, d); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// The steps do not depend on each other, so the next ones still run. The error can have values of a row.
			log.Printf("backups: the instance cleanup step %q failed: %s", step.name, remote.Redact(err.Error(), nil, nil))
		}
	}
	return nil
}

// expireInvitations deletes the invitations that are too old, each with the account that it made and nobody used.
func expireInvitations(ctx context.Context, d *live.Deps) error {
	emails, err := models.Pluck[models.TeamInvitation, string](d.Write.Context(ctx), "email", "id", "created_at < $1", phptime.DateTime(d.Now().AddDate(0, 0, -invitationDays)))
	if err != nil {
		return err
	}
	var failed error // One invitation does not stop the others.
	for _, email := range emails {
		failed = errors.Join(failed, d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			if _, err := u.Tx.ExecContext(ctx, `DELETE FROM team_invitations WHERE email = $1 AND created_at < $2`, email, phptime.DateTime(d.Now().AddDate(0, 0, -invitationDays))); err != nil {
				return err
			}
			return accounts.DeleteUnused(u, email)
		}))
	}
	return failed
}

func expireEmailChanges(ctx context.Context, d *live.Deps) error {
	_, err := d.DB.ExecContext(ctx, `UPDATE users SET pending_email = NULL, email_change_code = NULL, email_change_code_expires_at = NULL, updated_at = $1::timestamp
		WHERE email_change_code_expires_at < $1::timestamp`, phptime.DateTime(d.Now()))
	return err
}

func enabledBackups(ctx context.Context, d *live.Deps) ([]int64, error) {
	return models.Pluck[models.ScheduledDatabaseBackup, int64](d.Write.Context(ctx), "id", "id", "enabled")
}

// claimed runs a step at most once in an interval, over PHP and Go together. A step that fails runs again in the next job.
func claimed(ctx context.Context, d *live.Deps, key string, interval time.Duration, step func() error) error {
	added, err := d.Cache().Add(ctx, key, "1", interval)
	if err != nil || !added {
		return err
	}
	if err := step(); err != nil {
		return errors.Join(err, d.Cache().Forget(context.WithoutCancel(ctx), key))
	}
	return nil
}

func enforceRetention(ctx context.Context, d *live.Deps) error {
	return claimed(ctx, d, retentionClaim, 30*time.Minute, func() error {
		ids, err := enabledBackups(ctx, d)
		if err != nil {
			return err
		}
		for _, id := range ids {
			b, err := loadDatabaseSchedule(ctx, d, id)
			if err == nil {
				err = b.removeOld(ctx)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				log.Printf("backups: cannot apply the retention of schedule %d", id)
			}
		}
		return nil
	})
}

func deleteOrphanedThrottles(ctx context.Context, d *live.Deps) error {
	return claimed(ctx, d, throttleClaim, time.Hour, func() error {
		types, err := apiwrite.Column[string](ctx, d.DB, `SELECT DISTINCT notifiable_type FROM notification_throttles`)
		if err != nil {
			return err
		}
		for _, class := range types {
			orphans := sqltext.SQL(`DELETE FROM notification_throttles t WHERE notifiable_type = $1`)
			if table := throttled[class]; table != "" {
				orphans += ` AND NOT EXISTS (SELECT 1 FROM ` + table + ` x WHERE x.id = t.notifiable_id)`
			}
			if _, err := d.DB.ExecContext(ctx, orphans, class); err != nil {
				return err
			}
		}
		return nil
	})
}

// resendLostDeployments sends the jobs of deployments that started, but whose job no worker took. The process can stop between the
// commit and the queue, and Redis can lose its data. A job that only waits for a slot looks the same, so it can get copies, but
// only the first one runs. The new updated_at delays the next copy. Horizon would run each copy, so PHP gets none.
func resendLostDeployments(ctx context.Context, d *live.Deps) error {
	if !d.Queue.RunsInGo(`App\Jobs\ApplicationDeploymentJob`) {
		return nil
	}
	ids, err := apiwrite.Column[int64](ctx, d.DB, `UPDATE application_deployment_queues SET updated_at = $1
		WHERE status = 'in_progress' AND horizon_job_id IS NULL AND horizon_job_worker IS NULL AND updated_at < $2 RETURNING id`,
		phptime.DateTime(d.Now()), phptime.DateTime(d.Now().Add(-lostAfter)))
	if err != nil {
		return err
	}
	var failed error // One deployment does not stop the others.
	for _, id := range ids {
		deployment, err := models.Load[models.ApplicationDeploymentQueue](d.Write.Context(ctx), "id=$1", id)
		if err == nil && deployment != nil {
			err = d.Queue.Push(ctx, deployqueue.Job(deployment))
		}
		failed = errors.Join(failed, err)
	}
	return failed
}

// failStoppedDeployments is fail_deployments_of_stopped_workers().
func failStoppedDeployments(ctx context.Context, d *live.Deps) error {
	ids, err := apiwrite.Column[int64](ctx, d.DB, `SELECT q.id FROM application_deployment_queues q LEFT JOIN servers s ON s.id = q.server_id AND s.deleted_at IS NULL LEFT JOIN server_settings t ON t.server_id = s.id
		WHERE q.status = 'in_progress' AND (q.horizon_job_id IS NOT NULL OR q.horizon_job_worker IS NOT NULL)
			AND q.updated_at < $1::timestamp - make_interval(secs => GREATEST(COALESCE(t.dynamic_timeout, 3600), 0) + $2) ORDER BY q.id`, phptime.DateTime(d.Now()), stoppedGrace)
	if err != nil {
		return err
	}
	var failures error // One deployment does not stop the others.
	for _, id := range ids {
		failures = errors.Join(failures, failStoppedDeployment(ctx, d, id))
	}
	return failures
}

func failStoppedDeployment(ctx context.Context, d *live.Deps, id int64) error {
	failed := false
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		failed, err = deployqueue.Fail(u, id, stoppedReason)
		return err
	}); err != nil {
		return err
	}
	if !failed {
		return nil
	}
	// The helper container of the stopped worker can still run the build. PHP leaves out the server with the ID 0, the
	// Coolify host, so its helper stays there.
	servers, err := apiwrite.Column[int64](ctx, d.DB, `SELECT s.id FROM servers s JOIN application_deployment_queues q ON s.id IN (q.server_id, q.build_server_id) WHERE q.id = $1 AND s.deleted_at IS NULL ORDER BY s.id`, id)
	if err != nil {
		return err
	}
	for _, server := range servers {
		if err := d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\CleanupHelperContainersJob`, Args: handoff.Args{"server": handoff.Model("Server", server)}}); err != nil {
			return err
		}
	}
	return nil
}
