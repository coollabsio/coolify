package backups

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phptime"
	"app/internal/sqltext"
	"app/internal/throttle"
)

func init() {
	for name, job := range map[string]live.Job{"CheckMissingDatabaseBackupsJob": missingDatabaseBackups, "CheckMissingVolumeBackupsJob": missingVolumeBackups} {
		live.Register(name, job, live.Options{Timeout: 1800 * time.Second, Unique: &live.Unique{For: 1800 * time.Second}})
	}
}

// The last_execution_at of a database backup survives the deletion of its executions.
func missingDatabaseBackups(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return checkMissing(ctx, d, "ScheduledDatabaseBackup", `App\Notifications\Database\BackupMissing`, `
		SELECT b.id, b.team_id, t.id, b.missing_backup_notification_days, b.created_at,
			COALESCE(b.last_execution_at, (SELECT e.created_at FROM scheduled_database_backup_executions e WHERE e.scheduled_database_backup_id = b.id ORDER BY e.created_at DESC LIMIT 1)), COALESCE(b.database_type, ''), COALESCE(b.database_id, 0)
		FROM scheduled_database_backups b LEFT JOIN teams t ON t.id = b.team_id
		WHERE b.enabled AND b.missing_backup_notification_days > 0 AND ($1::bigint IS NULL OR b.id > $1) ORDER BY b.id LIMIT 100`,
		func(b *missing) (*int64, error) { return databaseServer(ctx, d.DB, b.kind, b.resource) })
}

func missingVolumeBackups(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	return checkMissing(ctx, d, "ScheduledVolumeBackup", `App\Notifications\VolumeBackup\BackupMissing`, `
		SELECT b.id, b.team_id, t.id, b.missing_backup_notification_days, b.created_at,
			(SELECT e.created_at FROM scheduled_volume_backup_executions e WHERE e.scheduled_volume_backup_id = b.id ORDER BY e.id DESC LIMIT 1), b.backupable_type, b.backupable_id
		FROM scheduled_volume_backups b LEFT JOIN teams t ON t.id = b.team_id
		WHERE b.enabled AND b.missing_backup_notification_days > 0 AND ($1::bigint IS NULL OR b.id > $1) ORDER BY b.id LIMIT 100`,
		func(b *missing) (*int64, error) { return volumeServer(ctx, d.DB, b.kind, b.resource) })
}

type missing struct {
	id, days, resource int64
	teamID, team       sql.NullInt64
	created, executed  sql.NullTime
	kind               string
}

func checkMissing(ctx context.Context, d *live.Deps, model, notification string, query sqltext.SQL, server func(*missing) (*int64, error)) error {
	for last := (sql.NullInt64{}); ; {
		batch, err := missingBatch(ctx, d.DB, query, last)
		if err != nil {
			return err
		}
		for _, b := range batch {
			last = sql.NullInt64{Int64: b.id, Valid: true}
			if err := notifyIfMissing(ctx, d, b, model, notification, server); err != nil {
				return err
			}
		}
		if len(batch) < 100 {
			return nil
		}
	}
}

func missingBatch(ctx context.Context, db *sqltext.DB, query sqltext.SQL, last sql.NullInt64) ([]*missing, error) {
	rows, err := db.QueryContext(ctx, query, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []*missing
	for rows.Next() {
		b := &missing{}
		if err := rows.Scan(&b.id, &b.teamID, &b.team, &b.days, &b.created, &b.executed, &b.kind, &b.resource); err != nil {
			return nil, err
		}
		batch = append(batch, b)
	}
	return batch, rows.Err()
}

func notifyIfMissing(ctx context.Context, d *live.Deps, b *missing, model, notification string, server func(*missing) (*int64, error)) error {
	active := b.executed
	if !active.Valid {
		active = b.created
	}
	now := d.Now().UTC()
	if !active.Valid || active.Time.After(now.AddDate(0, 0, -int(b.days))) {
		return nil
	}
	if !b.team.Valid {
		log.Printf("backups: %s %d has no team for the missing backup notification", model, b.id)
		return nil
	}
	if enabled, err := throttle.HasChannel(ctx, d.DB, b.team.Int64, "backup_failure"); err != nil || !enabled {
		return err
	}
	id, err := server(b)
	if err != nil {
		return err
	}
	if id != nil {
		// Another Coolify instance backs up a transferred server.
		if s, err := loadServer(ctx, d.DB, *id); err != nil || s != nil && s.IsTransferredAway() {
			return err
		}
	}
	// Once for each period without a backup.
	return throttle.SendOnce(ctx, d.DB, throttle.Subject{Model: model, ID: b.id}, notification, now, &active.Time, func() error {
		args := handoff.Args{"notifiable": handoff.Model("Team", b.team.Int64), "backup": handoff.Model(model, b.id), "lastExecutionAt": nil}
		if b.executed.Valid {
			args["lastExecutionAt"] = phptime.DateTime(b.executed.Time)
		}
		return d.Queue.Push(ctx, handoff.Job{Class: notification, Args: args})
	})
}
