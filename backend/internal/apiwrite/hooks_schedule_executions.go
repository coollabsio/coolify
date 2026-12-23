package apiwrite

import "os"

func init() {
	// RecordsWorkerHost: a host counts only the runs of its own workers.
	host := func(_ *Unit, rec *Record) error {
		if rec.Raw("worker_host") != nil {
			return nil
		}
		name, err := os.Hostname()
		if err != nil {
			return err
		}
		return rec.Set("worker_host", name)
	}
	for _, kind := range []string{"scheduled_task_execution", "scheduled_database_backup_execution", "scheduled_volume_backup_execution"} {
		RegisterHook(kind, "creating", host)
	}
	RegisterHook("scheduled_database_backup_execution", "created", func(u *Unit, rec *Record) error {
		_, err := u.Tx.ExecContext(u.Ctx, `UPDATE scheduled_database_backups SET last_execution_at = $1, updated_at = $2 WHERE id = $3`,
			rec.Raw("created_at"), u.Now().Format(timeFormat), Int(rec.Raw("scheduled_database_backup_id")))
		return err
	})
}
