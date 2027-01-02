package backups

import (
	"context"
	"database/sql"
	"slices"

	"app/internal/backupstorage"
	"app/internal/phptime"
	"app/internal/remote"
	"app/internal/sqltext"
)

func (l limits) none() bool { return l.amount <= 0 && l.days <= 0 && l.gigabytes <= 0 }

// outside is executionsOutsideRetention() of volume backups. list has the newest execution first. The days count from
// now, and everything after the first execution over the storage limit goes, but never the newest one.
func (b *volumeSchedule) outside(l limits, list []kept) []kept {
	var out []kept
	oldest := b.Now().UTC().AddDate(0, 0, -int(l.days))
	var total int64
	over := false
	for i, k := range list {
		total += k.size
		over = over || l.gigabytes > 0 && i > 0 && float64(total) > l.gigabytes*(1<<30)
		if l.amount > 0 && int64(i) >= l.amount || l.days > 0 && k.created.Before(oldest) || over {
			out = append(out, k)
		}
	}
	return out
}

func (b *volumeSchedule) keptExecutions(ctx context.Context, where sqltext.SQL) ([]kept, error) {
	rows, err := b.DB.QueryContext(ctx, `SELECT x.id, COALESCE(NULLIF(x.filename, '0'), ''), COALESCE(x.size, 0), x.created_at FROM scheduled_volume_backup_executions x
		WHERE x.scheduled_volume_backup_id = $1 AND x.status = 'success' AND `+where+` ORDER BY x.created_at DESC, x.id DESC`, b.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []kept
	for rows.Next() {
		var k kept
		if err := rows.Scan(&k.id, &k.filename, &k.size, &k.created); err != nil {
			return nil, err
		}
		list = append(list, k)
	}
	return list, rows.Err()
}

// removeOld is removeExpiredBackups().
func (b *volumeSchedule) removeOld(ctx context.Context, server *remote.Server) error {
	if !b.local.none() {
		list, err := b.keptExecutions(ctx, "NOT x.local_storage_deleted")
		if err != nil {
			return err
		}
		if files, ids := filenames(b.outside(b.local, list)); len(files) > 0 {
			if err := backupstorage.DeleteLocal(ctx, b.Deps, server, true, files...); err != nil {
				return err
			}
			if _, err := b.DB.ExecContext(ctx, `UPDATE scheduled_volume_backup_executions SET local_storage_deleted = true, updated_at = $2 WHERE id = ANY($1)`, ids, phptime.DateTime(b.Now())); err != nil {
				return err
			}
		}
	}
	if b.saveS3 && !b.remote.none() {
		if err := b.removeOldCopies(ctx); err != nil {
			return err
		}
	}
	// A record goes when no file is left and no recovery needs it.
	_, err := b.DB.ExecContext(ctx, `DELETE FROM scheduled_volume_backup_executions x WHERE x.scheduled_volume_backup_id = $1 AND x.local_storage_deleted AND NOT x.stop_recovery_pending
		AND NOT x.s3_cleanup_pending AND NOT EXISTS (SELECT 1 FROM volume_backup_s3_replicas r WHERE r.execution_id = x.id AND `+backupstorage.LiveCopy+`)`, b.id)
	return err
}

// removeOldCopies applies the limits to the copies of each storage.
func (b *volumeSchedule) removeOldCopies(ctx context.Context) error {
	list, err := b.keptExecutions(ctx, `EXISTS (SELECT 1 FROM volume_backup_s3_replicas r WHERE r.execution_id = x.id AND `+backupstorage.LiveCopy+`)`)
	if err != nil {
		return err
	}
	type copies struct {
		storage  sql.NullInt64 // The value of the replicas, also when the storage is gone.
		exists   bool
		replicas map[int64]int64 // By execution.
	}
	var storages []*copies
	rows, err := b.DB.QueryContext(ctx, `SELECT r.id, r.execution_id, r.s3_storage_id, t.id IS NOT NULL FROM volume_backup_s3_replicas r JOIN scheduled_volume_backup_executions x ON x.id = r.execution_id
		LEFT JOIN s3_storages t ON t.id = r.s3_storage_id WHERE x.scheduled_volume_backup_id = $1 AND x.status = 'success' AND `+backupstorage.LiveCopy+` ORDER BY x.created_at DESC, x.id DESC, r.id`, b.id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, execution int64
		c := &copies{replicas: map[int64]int64{}}
		if err := rows.Scan(&id, &execution, &c.storage, &c.exists); err != nil {
			return err
		}
		if i := slices.IndexFunc(storages, func(o *copies) bool { return o.storage == c.storage }); i >= 0 {
			c = storages[i]
		} else {
			storages = append(storages, c)
		}
		if c.replicas[execution] == 0 {
			c.replicas[execution] = id
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, c := range storages {
		var here []kept
		for _, k := range list {
			if c.replicas[k.id] != 0 {
				here = append(here, k)
			}
		}
		old := b.outside(b.remote, here)
		if len(old) == 0 {
			continue
		}
		files, executions := filenames(old)
		if c.exists && len(files) > 0 {
			if err := deleteObjects(ctx, b.Deps, c.storage.Int64, files); err != nil {
				return err
			}
		}
		var gone []int64
		for _, id := range executions {
			gone = append(gone, c.replicas[id])
		}
		if err := backupstorage.Volume.MarkDeleted(ctx, b.Deps, gone); err != nil {
			return err
		}
		for _, id := range executions {
			if err := backupstorage.Volume.RefreshSummary(ctx, b.Deps, id); err != nil {
				return err
			}
		}
	}
	return nil
}
