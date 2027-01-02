package apiwrite

import (
	"strings"

	"app/internal/phpvalue"
	"app/internal/sqltext"
)

func init() {
	trimmed := func(_ *Unit, _ *Record, value any) (any, error) {
		if !Bool(value) {
			return nil, nil
		}
		return phpvalue.Trim(String(value)), nil
	}
	RegisterMutator("s3_storage", "region", trimmed)
	RegisterMutator("s3_storage", "bucket", trimmed)
	RegisterMutator("s3_storage", "endpoint", setS3Endpoint)
	RegisterHook("s3_storage", "deleting", detachS3Storage)
}

// setS3Endpoint is S3Storage::endpoint(). Another host or port is another server, so the saved SFTP host key no longer
// applies, and the storage needs a new connection test.
func setS3Endpoint(u *Unit, rec *Record, value any) (any, error) {
	next := any(nil)
	if Bool(value) {
		next = phpvalue.Trim(String(value))
	}
	previous := rec.raw.Get("endpoint")
	server := func(endpoint any) phpvalue.URL {
		parsed, _ := phpvalue.ParseURL(String(endpoint))
		return phpvalue.URL{Host: strings.ToLower(strings.Trim(parsed.Host, "[]")), Port: parsed.Port, HasPort: parsed.HasPort}
	}
	if previous == nil || server(previous) == server(next) {
		return next, nil
	}
	if rec.raw.Get("sftp_host_key") != nil {
		rec.raw.Set("is_usable", false)
	}
	rec.raw.Set("sftp_host_key", nil)
	return next, nil
}

type s3BackupModel struct {
	backup             string
	backups            sqltext.SQL
	pivot, pivotKey    sqltext.SQL
	replica, execution string
}

var s3BackupModels = []s3BackupModel{
	{"scheduled_database_backup", "scheduled_database_backups", "scheduled_database_backup_s3_storage", "scheduled_database_backup_id", "database_backup_s3_replica", "scheduled_database_backup_execution"},
	{"scheduled_volume_backup", "scheduled_volume_backups", "scheduled_volume_backup_s3_storage", "scheduled_volume_backup_id", "volume_backup_s3_replica", "scheduled_volume_backup_execution"},
}

// detachS3Storage is S3Storage::detachFromBackups(). A schedule moves its primary destination to a remaining storage, or
// stops S3 backups when none remains. The copies in the storage count as deleted.
func detachS3Storage(u *Unit, storage *Record) error {
	for _, m := range s3BackupModels {
		backups, err := u.List(m.backup, "id", "s3_storage_id=$1 OR EXISTS (SELECT 1 FROM "+m.pivot+" p WHERE p."+m.pivotKey+"="+m.backups+".id AND p.s3_storage_id=$1)", storage.ID())
		if err != nil {
			return err
		}
		for _, backup := range backups {
			if err := u.detachBackup(m, backup, storage.ID()); err != nil {
				return err
			}
		}
	}
	for _, m := range s3BackupModels {
		replicas, err := u.List(m.replica, "id", "s3_storage_id=$1 AND NOT s3_storage_deleted", storage.ID())
		if err != nil {
			return err
		}
		for _, replica := range replicas {
			if err := replica.Set("s3_storage_deleted", true); err != nil {
				return err
			}
			if err := u.Save(replica); err != nil {
				return err
			}
			if err := u.refreshS3Summary(m, replica.Raw("execution_id")); err != nil {
				return err
			}
		}
	}
	_, err := u.Tx.ExecContext(u.Ctx, `UPDATE scheduled_volume_backup_executions x SET s3_cleanup_pending=false, updated_at=$2::timestamp WHERE s3_cleanup_pending
 AND EXISTS (SELECT 1 FROM volume_backup_s3_replicas r WHERE r.execution_id=x.id AND r.s3_storage_id=$1)
 AND NOT EXISTS (SELECT 1 FROM volume_backup_s3_replicas r WHERE r.execution_id=x.id AND NOT r.s3_storage_deleted AND r.s3_uploaded IS NOT TRUE)`,
		storage.ID(), u.Now().Format(timeFormat))
	return err
}

func (u *Unit) detachBackup(m s3BackupModel, backup *Record, storage int64) error {
	rows, err := u.Tx.QueryContext(u.Ctx, "SELECT s.id FROM s3_storages s JOIN "+m.pivot+" p ON s.id=p.s3_storage_id WHERE p."+m.pivotKey+"=$1 AND s.id<>$2", backup.ID(), storage)
	if err != nil {
		return err
	}
	defer rows.Close()
	primary := any(nil)
	for first := true; rows.Next(); first = false {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if first || id == Int(backup.Raw("s3_storage_id")) {
			primary = id
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+m.pivot+" WHERE "+m.pivotKey+"=$1 AND s3_storage_id=$2", backup.ID(), storage); err != nil {
		return err
	}
	if err := backup.Set("s3_storage_id", primary); err != nil {
		return err
	}
	if err := u.Save(backup); err != nil {
		return err
	}
	if primary != nil || !Bool(backup.Raw("save_s3")) {
		return nil
	}
	if err := backup.Set("save_s3", false); err != nil {
		return err
	}
	return u.Save(backup)
}

// refreshS3Summary is HasS3Replicas::refreshS3Summary().
func (u *Unit) refreshS3Summary(m s3BackupModel, id any) error {
	execution, err := u.Load(m.execution, "id=$1", id)
	if err != nil || execution == nil {
		return err
	}
	replicas, err := u.List(m.replica, "id", "execution_id=$1", id)
	if err != nil || len(replicas) == 0 {
		return err
	}
	uploaded, deleted := 0, 0
	for _, replica := range replicas {
		if Bool(replica.Raw("s3_uploaded")) {
			uploaded++
			if Bool(replica.Raw("s3_storage_deleted")) {
				deleted++
			}
		}
	}
	if err := execution.Fill(M("s3_uploaded", uploaded == len(replicas), "s3_storage_deleted", uploaded > 0 && deleted == uploaded)); err != nil {
		return err
	}
	return u.Save(execution)
}

// PinSFTPHostKey saves the first host key of a storage, only while the saved row still has the tested endpoint and no
// key. A test that started before an endpoint change then cannot save the key of the old server.
func (u *Unit) PinSFTPHostKey(storage *Record, hostKey string) (bool, error) {
	result, err := u.Tx.ExecContext(u.Ctx, "UPDATE s3_storages SET sftp_host_key=$3, updated_at=$4::timestamp WHERE id=$1 AND endpoint=$2 AND sftp_host_key IS NULL",
		storage.ID(), storage.raw.Get("endpoint"), hostKey, u.Now().Format(timeFormat))
	if err != nil {
		return false, err
	}
	saved, err := result.RowsAffected()
	if err != nil || saved == 0 {
		return false, err
	}
	storage.raw.Set("sftp_host_key", hostKey)
	storage.original.Set("sftp_host_key", hostKey)
	return true, nil
}
