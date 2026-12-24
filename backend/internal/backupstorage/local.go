package backupstorage

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/stopping"
)

// Root is backup_dir().
const Root = "/data/coolify/backups"

// DirectoryCommands is backupDirectoryCommands(): only the owner can open the directory.
func DirectoryCommands(s *remote.Server, directory string) []string {
	quoted := remote.Quote(directory)
	if s.IsNonRoot() {
		return []string{"mkdir -p " + quoted, fmt.Sprintf("find %s -user root -exec chown -h %s:%[2]s {} + && chmod o-rwx %[1]s", quoted, s.User), "chmod 700 " + quoted}
	}
	return []string{"mkdir -p /data/coolify && chmod 700 /data/coolify || true", "mkdir -p " + quoted, "chmod 700 " + quoted}
}

// DeleteLocal is deleteBackupsLocally(): it removes the files, and then their folder and its parent when they are empty.
// With must, a failed removal is an error.
func DeleteLocal(ctx context.Context, d *live.Deps, s *remote.Server, must bool, files ...string) error {
	if len(files) == 0 {
		return nil
	}
	if _, err := d.Remote.Run(ctx, s, []string{"rm -f " + stopping.QuoteAll(files)}, remote.Opts{IgnoreErrors: !must}); err != nil {
		return err
	}
	var folders []string
	for _, file := range files {
		if folder := path.Dir(file); !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	for _, folder := range folders {
		for _, current := range []string{folder, path.Dir(folder)} {
			quoted := remote.Quote(current)
			out, err := d.Remote.Run(ctx, s, []string{`[ -d ` + quoted + ` ] && [ -z "$(ls -A ` + quoted + `)" ] && echo 'empty' || echo 'not empty'`}, remote.Opts{IgnoreErrors: true})
			if err != nil {
				return err
			}
			if out.Text != "empty" {
				break
			}
			if _, err := d.Remote.Run(ctx, s, []string{"rmdir " + quoted}, remote.Opts{IgnoreErrors: true}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Compressor prints the compression command for a helper container. percentage is the share of the CPUs that it may use.
func Compressor(percentage int64) string {
	if !slices.Contains([]int64{25, 50, 75, 100}, percentage) {
		percentage = 25
	}
	return fmt.Sprintf(`if command -v pigz >/dev/null 2>&1; then printf 'pigz -3 -p %%s' "$(( ($(nproc) * %d + 99) / 100 ))"; else printf 'gzip -3'; fi`, percentage)
}

// Kind names the tables of a backup execution and its copies.
type Kind struct {
	Execution, Replica          string // Models of apiwrite.
	Executions, Replicas        string
	Schedules, ScheduleKey      string
	Destinations, DestinationID string
}

// The two kinds of backup schedules.
var (
	Database = Kind{"scheduled_database_backup_execution", "database_backup_s3_replica", "scheduled_database_backup_executions", "database_backup_s3_replicas",
		"scheduled_database_backups", "scheduled_database_backup_id", "scheduled_database_backup_s3_storage", "scheduled_database_backup_id"}
	Volume = Kind{"scheduled_volume_backup_execution", "volume_backup_s3_replica", "scheduled_volume_backup_executions", "volume_backup_s3_replicas",
		"scheduled_volume_backups", "scheduled_volume_backup_id", "scheduled_volume_backup_s3_storage", "scheduled_volume_backup_id"}
)

// LiveCopy is the condition of a replica r that is still in its storage.
const LiveCopy = "r.s3_uploaded AND NOT r.s3_storage_deleted"

// Selected is selectedS3Storages(): the destinations of a schedule by name, the primary one first.
func (k Kind) Selected(ctx context.Context, d *live.Deps, schedule int64) ([]*Storage, error) {
	list, err := Load(ctx, d, "(id = (SELECT s3_storage_id FROM "+k.Schedules+" WHERE id = "+fmt.Sprint(schedule)+")) DESC NULLS LAST, name, id",
		"id IN (SELECT s3_storage_id FROM "+k.Destinations+" WHERE "+k.DestinationID+" = $1)", schedule)
	if err != nil || len(list) > 0 {
		return list, err
	}
	return Load(ctx, d, "id", "id = (SELECT s3_storage_id FROM "+k.Schedules+" WHERE id = $1)", schedule)
}

// NeedsPHP reports copies of a schedule on a storage that only PHP can reach.
func (k Kind) NeedsPHP(ctx context.Context, d *live.Deps, schedule int64) (found bool, err error) {
	err = d.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM s3_storages t WHERE t.type <> 's3' AND (
		t.id = (SELECT s3_storage_id FROM `+k.Schedules+` WHERE id = $1 AND save_s3) OR
		EXISTS (SELECT 1 FROM `+k.Destinations+` p JOIN `+k.Schedules+` b ON b.id = p.`+k.DestinationID+` WHERE p.s3_storage_id = t.id AND b.id = $1 AND b.save_s3) OR
		EXISTS (SELECT 1 FROM `+k.Replicas+` r JOIN `+k.Executions+` x ON x.id = r.execution_id WHERE r.s3_storage_id = t.id AND x.`+k.ScheduleKey+` = $1 AND `+LiveCopy+`)))`, schedule).Scan(&found)
	return found, err
}

// RefreshSummary is refreshS3Summary(): the execution counts as uploaded when every copy uploaded, and as deleted when
// every uploaded copy is deleted.
func (k Kind) RefreshSummary(ctx context.Context, d *live.Deps, execution int64) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		replicas, err := u.List(k.Replica, "id", "execution_id = $1", execution)
		if err != nil || len(replicas) == 0 {
			return err
		}
		uploaded, deleted, count := true, true, 0
		for _, r := range replicas {
			if !apiwrite.Bool(r.Raw("s3_uploaded")) {
				uploaded = false
				continue
			}
			count++
			deleted = deleted && apiwrite.Bool(r.Raw("s3_storage_deleted"))
		}
		row, err := u.Load(k.Execution, "id = $1", execution)
		if err != nil || row == nil {
			return err
		}
		if err := row.Fill(apiwrite.M("s3_uploaded", uploaded, "s3_storage_deleted", count > 0 && deleted)); err != nil {
			return err
		}
		return u.Save(row)
	})
}

// MarkDeleted records that copies are gone from their storage.
func (k Kind) MarkDeleted(ctx context.Context, d *live.Deps, replicas []int64) error {
	_, err := d.DB.ExecContext(ctx, `UPDATE `+k.Replicas+` SET s3_storage_deleted = true, updated_at = $2 WHERE id = ANY($1)`, replicas, d.Now().UTC().Format(time.DateTime))
	return err
}

var unsafeInName = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

// SafeName is backupFilenamePart(). PHP replaces each byte of a multibyte character.
func SafeName(text string) string {
	return unsafeInName.ReplaceAllStringFunc(text, func(char string) string { return strings.Repeat("-", len(char)) })
}
