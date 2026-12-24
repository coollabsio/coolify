package backups

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/live"
)

const (
	invitationDays  = 3
	retentionClaim  = "backup-retention-enforcement"
	throttleClaim   = "notification-throttle-orphan-cleanup"
	stoppedGrace    = 600
	stoppedReason   = "Deployment failed: the worker that ran it stopped, for example because the Coolify host ran out of memory. Check the free memory and deploy again."
	downloadsPrefix = "coolify-file-downloads/"
)

// The models that a NotificationThrottle can belong to.
var throttled = map[string]string{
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
	if !list[0].IsS3() || list[0].Unreadable {
		return live.ErrRunInPHP
	}
	if err := list[0].DeleteObjects(ctx, d, []string{args.Key}); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The disk of PHP does not throw. The lifecycle rule of the bucket deletes the object later.
		log.Printf("backups: cannot delete a file download from storage %d", args.Storage)
	}
	return nil
}

func cleanupInstance(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	if needs, err := cleanupNeedsPHP(ctx, d); err != nil || needs {
		if err == nil {
			err = live.ErrRunInPHP
		}
		return err
	}
	for _, step := range []func(context.Context, *live.Deps) error{expireInvitations, expireEmailChanges, enforceRetention, deleteOrphanedThrottles, failStoppedDeployments} {
		if err := step(ctx, d); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Print("backups: the cleanup of the instance failed")
			return nil
		}
	}
	return nil
}

// cleanupNeedsPHP finds work that Go cannot do: the deletion of an unused invited account with its team, backup copies on
// a storage that is not S3, and throttles of an unknown model.
func cleanupNeedsPHP(ctx context.Context, d *live.Deps) (needs bool, err error) {
	if err := d.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM team_invitations i JOIN users u ON u.email = i.email
		WHERE i.created_at < $1 AND u.email_verified_at IS NULL AND u.force_password_reset)`, stamp(d.Now().AddDate(0, 0, -invitationDays))).Scan(&needs); err != nil || needs {
		return needs, err
	}
	if _, claimed, err := cache(d).Get(ctx, retentionClaim); err != nil {
		return false, err
	} else if !claimed {
		ids, err := enabledBackups(ctx, d)
		if err != nil {
			return false, err
		}
		for _, id := range ids {
			if needs, err := backupstorage.Database.NeedsPHP(ctx, d, id); err != nil || needs {
				return needs, err
			}
		}
	}
	types, err := throttledTypes(ctx, d)
	return slices.ContainsFunc(types, func(class string) bool { return throttled[class] == "" }), err
}

func expireInvitations(ctx context.Context, d *live.Deps) error {
	_, err := d.DB.ExecContext(ctx, `DELETE FROM team_invitations WHERE created_at < $1`, stamp(d.Now().AddDate(0, 0, -invitationDays)))
	return err
}

func expireEmailChanges(ctx context.Context, d *live.Deps) error {
	_, err := d.DB.ExecContext(ctx, `UPDATE users SET pending_email = NULL, email_change_code = NULL, email_change_code_expires_at = NULL, updated_at = $1::timestamp
		WHERE email_change_code_expires_at < $1::timestamp`, stamp(d.Now()))
	return err
}

func enabledBackups(ctx context.Context, d *live.Deps) ([]int64, error) {
	return column[int64](ctx, d, `SELECT id FROM scheduled_database_backups WHERE enabled ORDER BY id`)
}

func column[T any](ctx context.Context, d *live.Deps, query string, args ...any) (list []T, err error) {
	rows, err := d.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var value T
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		list = append(list, value)
	}
	return list, rows.Err()
}

// claimed runs a step at most once in an interval, over PHP and Go together. A step that fails runs again in the next job.
func claimed(ctx context.Context, d *live.Deps, key string, interval time.Duration, step func() error) error {
	added, err := cache(d).Add(ctx, key, "1", interval)
	if err != nil || !added {
		return err
	}
	if err := step(); err != nil {
		log.Printf("backups: %s failed", key)
		return cache(d).Forget(context.WithoutCancel(ctx), key)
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

func throttledTypes(ctx context.Context, d *live.Deps) ([]string, error) {
	return column[string](ctx, d, `SELECT DISTINCT notifiable_type FROM notification_throttles`)
}

func deleteOrphanedThrottles(ctx context.Context, d *live.Deps) error {
	return claimed(ctx, d, throttleClaim, time.Hour, func() error {
		types, err := throttledTypes(ctx, d)
		if err != nil {
			return err
		}
		for _, class := range types {
			table := throttled[class]
			if table == "" {
				continue // It appeared after the check. The next run gives it to PHP.
			}
			if _, err := d.DB.ExecContext(ctx, `DELETE FROM notification_throttles t WHERE notifiable_type = $1 AND NOT EXISTS (SELECT 1 FROM `+table+` x WHERE x.id = t.notifiable_id)`, class); err != nil {
				return err
			}
		}
		return nil
	})
}

// failStoppedDeployments is fail_deployments_of_stopped_workers().
func failStoppedDeployments(ctx context.Context, d *live.Deps) error {
	ids, err := column[int64](ctx, d, `SELECT q.id FROM application_deployment_queues q LEFT JOIN servers s ON s.id = q.server_id AND s.deleted_at IS NULL LEFT JOIN server_settings t ON t.server_id = s.id
		WHERE q.status = 'in_progress' AND (q.horizon_job_id IS NOT NULL OR q.horizon_job_worker IS NOT NULL)
			AND q.updated_at < $1::timestamp - make_interval(secs => GREATEST(COALESCE(t.dynamic_timeout, 3600), 0) + $2) ORDER BY q.id`, stamp(d.Now()), stoppedGrace)
	if err != nil {
		return err
	}
	for _, id := range ids {
		failed := false
		if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
			failed, err = deployqueue.Fail(u, id, stoppedReason)
			return err
		}); err != nil {
			return err
		}
		if !failed {
			continue
		}
		// The helper container of the stopped worker can still run the build. PHP leaves out the server with the ID 0.
		servers, err := column[int64](ctx, d, `SELECT s.id FROM servers s JOIN application_deployment_queues q ON s.id IN (q.server_id, q.build_server_id) WHERE q.id = $1 AND s.id <> 0 AND s.deleted_at IS NULL ORDER BY s.id`, id)
		if err != nil {
			return err
		}
		for _, server := range servers {
			if err := d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\CleanupHelperContainersJob`, Args: handoff.Args{"server": handoff.Model("Server", server)}}); err != nil {
				return err
			}
		}
	}
	return nil
}
