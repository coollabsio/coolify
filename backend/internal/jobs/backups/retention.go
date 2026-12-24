package backups

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"app/internal/backupstorage"
	"app/internal/live"
	"app/internal/schedule"
)

// limits are the retention settings of one place, the server or the storages. Zero means no limit.
type limits struct {
	amount, days int64
	gigabytes    float64
}

// kept is a successful execution that still has its file.
type kept struct {
	id       int64
	database string
	filename string // Empty without a usable name.
	size     int64
	created  time.Time
}

// outside is backupExecutionsOutsideRetention(). list has the newest execution first. The amount and the days apply to
// each active database, and the storage limit to all together, but it keeps the newest backup of each active database.
// The other backups count against the whole schedule.
func (l limits) outside(list []kept, active []string) []kept {
	if len(list) == 0 {
		return nil
	}
	var out []kept
	drop := func(k kept) {
		if !slices.ContainsFunc(out, func(o kept) bool { return o.id == k.id }) {
			out = append(out, k)
		}
	}
	isActive := func(k kept) bool { return slices.Contains(active, k.database) }
	var names []string
	groups := map[string][]kept{}
	for _, k := range list {
		if isActive(k) {
			if groups[k.database] == nil {
				names = append(names, k.database)
			}
			groups[k.database] = append(groups[k.database], k)
		}
	}
	expired := func(newest time.Time) time.Time { return newest.UTC().AddDate(0, 0, -int(l.days)) }
	newest := map[int64]bool{}
	for _, name := range names {
		group := groups[name]
		newest[group[0].id] = true
		for i, k := range group {
			if l.amount > 0 && int64(i) >= l.amount {
				drop(k)
			}
		}
		for _, k := range group {
			if l.days > 0 && k.created.Before(expired(group[0].created)) {
				drop(k)
			}
		}
	}
	for i, k := range list {
		if l.amount > 0 && int64(i) >= l.amount && !isActive(k) {
			drop(k)
		}
	}
	for _, k := range list {
		if l.days > 0 && !isActive(k) && k.created.Before(expired(list[0].created)) {
			drop(k)
		}
	}
	if l.gigabytes > 0 {
		var total int64
		for _, k := range list {
			if newest[k.id] {
				continue
			}
			if total += k.size; float64(total) > l.gigabytes*(1<<30) {
				drop(k)
			}
		}
	}
	return out
}

func filenames(list []kept) (files []string, ids []int64) {
	for _, k := range list {
		ids = append(ids, k.id)
		if k.filename != "" {
			files = append(files, k.filename)
		}
	}
	return files, ids
}

// keptExecutions reads executions of the schedule, the newest first.
func (b *databaseSchedule) keptExecutions(ctx context.Context, where string, args ...any) ([]kept, error) {
	rows, err := b.DB.QueryContext(ctx, `SELECT x.id, COALESCE(x.database_name, ''), COALESCE(NULLIF(x.filename, '0'), ''), COALESCE(x.size::text, ''), x.created_at
		FROM scheduled_database_backup_executions x WHERE x.scheduled_database_backup_id = $1 AND `+where+` ORDER BY x.created_at DESC, x.id DESC`, append([]any{b.id}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []kept
	for rows.Next() {
		var k kept
		var size string
		if err := rows.Scan(&k.id, &k.database, &k.filename, &size, &k.created); err != nil {
			return nil, err
		}
		k.size = phpInt(size)
		list = append(list, k)
	}
	return list, rows.Err()
}

// activeNames is activeDatabaseNames(): the database_name values of the next run.
func (b *databaseSchedule) activeNames(ctx context.Context) ([]string, error) {
	if b.instance() {
		return []string{"coolify"}, nil
	}
	var kind, sqlite string
	source, err := b.source(ctx)
	if err != nil {
		return nil, err
	}
	if source != nil {
		kind = source.kind
		sqlite = source.Text("sqlite_databases")
	}
	split := func(text, separator string, name func(string) string) (names []string) {
		for part := range strings.SplitSeq(text, separator) {
			if part = name(part); part != "" && part != "0" {
				names = append(names, part)
			}
		}
		return names
	}
	databases := b.databases.String
	if strings.Contains(kind, "mongo") {
		if !schedule.Filled(databases) {
			databases = "*"
		}
		return split(databases, "|", func(name string) string {
			if trim(name) == "*" {
				return "all"
			}
			name, _, _ = strings.Cut(name, ":")
			return trim(name)
		}), nil
	}
	if b.dumpAll && isSQL(kind) {
		return []string{"all"}, nil
	}
	if !schedule.Filled(databases) && b.model == "StandaloneSqlite" {
		databases = sqlite
	}
	if !schedule.Filled(databases) {
		var name string
		err := b.DB.QueryRowContext(ctx, `SELECT database_name FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id = $1 AND database_name IS NOT NULL ORDER BY created_at DESC LIMIT 1`, b.id).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (name == "" || name == "0") {
			return nil, nil
		}
		return []string{name}, err
	}
	return split(databases, ",", trim), nil
}

// removeOld is removeOldBackups(). When the server cannot delete its files, the executions stay, and the error comes back
// after the storages were cleaned, so that the next run tries again.
func (b *databaseSchedule) removeOld(ctx context.Context) error {
	localError := b.removeOldLocal(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if b.saveS3 {
		if err := b.removeOldCopies(ctx); err != nil {
			return err
		}
	}
	// A record goes when no local file and no copy is left.
	if _, err := b.DB.ExecContext(ctx, `DELETE FROM scheduled_database_backup_executions x WHERE x.scheduled_database_backup_id = $1 AND x.local_storage_deleted
		AND NOT EXISTS (SELECT 1 FROM database_backup_s3_replicas r WHERE r.execution_id = x.id AND `+backupstorage.LiveCopy+`)`, b.id); err != nil {
		return err
	}
	return localError
}

func (b *databaseSchedule) removeOldLocal(ctx context.Context) error {
	where := "x.status = 'success' AND NOT x.local_storage_deleted"
	if b.disableLocal {
		// The local file stays until a storage has a copy.
		where += " AND EXISTS (SELECT 1 FROM database_backup_s3_replicas r WHERE r.execution_id = x.id AND " + backupstorage.LiveCopy + ")"
	}
	list, err := b.keptExecutions(ctx, where)
	if err != nil {
		return err
	}
	active, err := b.activeNames(ctx)
	if err != nil {
		return err
	}
	list = b.local.outside(list, active)
	if len(list) == 0 {
		return nil
	}
	source, err := b.source(ctx)
	if err != nil {
		return err
	}
	if source == nil {
		return errNoDatabase
	}
	if source.server == nil {
		return nil
	}
	files, ids := filenames(list)
	if len(files) == 0 {
		return nil
	}
	server, err := loadServer(ctx, b.DB, *source.server)
	if err != nil || server == nil {
		return err
	}
	if err := backupstorage.DeleteLocal(ctx, b.Deps, server, true, files...); err != nil {
		return err
	}
	_, err = b.DB.ExecContext(ctx, `UPDATE scheduled_database_backup_executions SET local_storage_deleted = true, updated_at = $2 WHERE id = ANY($1)`, ids, stamp(b.Now()))
	return err
}

type replica struct {
	id, execution int64
	storage       sql.NullInt64 // Null when the storage is gone.
}

// removeOldCopies is deleteOldBackupsFromS3(): each storage keeps its own copies within the same limits.
func (b *databaseSchedule) removeOldCopies(ctx context.Context) error {
	rows, err := b.DB.QueryContext(ctx, `SELECT r.id, r.execution_id, t.id FROM database_backup_s3_replicas r JOIN scheduled_database_backup_executions x ON x.id = r.execution_id
		LEFT JOIN s3_storages t ON t.id = r.s3_storage_id WHERE x.scheduled_database_backup_id = $1 AND x.status = 'success' AND `+backupstorage.LiveCopy+` ORDER BY r.id`, b.id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var gone, executions, storages []int64
	copies := map[int64][]replica{}
	remove := func(r replica) {
		gone = append(gone, r.id)
		if !slices.Contains(executions, r.execution) {
			executions = append(executions, r.execution)
		}
	}
	for rows.Next() {
		var r replica
		if err := rows.Scan(&r.id, &r.execution, &r.storage); err != nil {
			return err
		}
		if !r.storage.Valid {
			remove(r)
			continue
		}
		if copies[r.storage.Int64] == nil {
			storages = append(storages, r.storage.Int64)
		}
		copies[r.storage.Int64] = append(copies[r.storage.Int64], r)
	}
	if err := cmp.Or(rows.Err(), rows.Close()); err != nil {
		return err
	}
	active, err := b.activeNames(ctx)
	if err != nil {
		return err
	}
	for _, id := range storages {
		var in []int64
		for _, r := range copies[id] {
			in = append(in, r.execution)
		}
		list, err := b.keptExecutions(ctx, "x.id = ANY($2)", in)
		if err != nil {
			return err
		}
		files, old := filenames(b.remote.outside(list, active))
		if len(files) == 0 {
			continue
		}
		if err := deleteObjects(ctx, b.Deps, id, files); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("backups: cannot delete old copies of schedule %d in storage %d", b.id, id)
			continue
		}
		for _, r := range copies[id] {
			if slices.Contains(old, r.execution) {
				remove(r)
			}
		}
	}
	if len(gone) == 0 {
		return nil
	}
	if err := backupstorage.Database.MarkDeleted(ctx, b.Deps, gone); err != nil {
		return err
	}
	for _, id := range executions {
		if err := backupstorage.Database.RefreshSummary(ctx, b.Deps, id); err != nil {
			return err
		}
	}
	return nil
}

func deleteObjects(ctx context.Context, d *live.Deps, storage int64, files []string) error {
	list, err := backupstorage.Load(ctx, d, "id", "id = $1", storage)
	if err != nil {
		return err
	}
	if len(list) == 0 || !list[0].IsS3() || list[0].Unreadable {
		return errors.New("One or more S3 backup files could not be deleted.")
	}
	return list[0].DeleteObjects(ctx, d, files)
}

func trim(text string) string { return strings.Trim(text, " \t\n\r\x00\v") }

func isSQL(kind string) bool {
	return strings.Contains(kind, "postgres") || strings.Contains(kind, "mysql") || strings.Contains(kind, "mariadb")
}
