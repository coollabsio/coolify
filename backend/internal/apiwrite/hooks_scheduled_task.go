package apiwrite

import "app/internal/sqltext"

import "slices"

func init() {
	// A task that is enabled again starts a new failure streak, and its next failure notifies at once.
	RegisterHook("scheduled_task", "saving", func(_ *Unit, task *Record) error {
		if !Bool(task.Raw("enabled")) || !slices.Contains(task.Dirty(), "enabled") {
			return nil
		}
		return task.Fill(M("consecutive_failures", int64(0), "failing_since", nil, "disabled_reason", nil))
	})
	RegisterHook("scheduled_task", "saved", func(u *Unit, task *Record) error {
		if !Bool(task.Raw("enabled")) || !slices.Contains(task.Changed, "enabled") {
			return nil
		}
		_, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM notification_throttles WHERE notifiable_type=$1 AND notifiable_id=$2 AND notification=$3",
			task.Model.Class, task.ID(), `App\Notifications\ScheduledTask\TaskFailed`)
		return err
	})
	RegisterHook("scheduled_task", "deleting", func(u *Unit, task *Record) error {
		_, err := DeleteTaskExecutions(u, "id=$1", task.ID())
		return err
	})
}

// DeleteTaskExecutions locks the tasks before deleting their runs, which have no foreign key.
// ScheduledTaskJob takes the same lock before it creates a run. Bulk deletes use the locked IDs.
func DeleteTaskExecutions(u *Unit, condition sqltext.SQL, args ...any) ([]int64, error) {
	ids, err := Column[int64](u.Ctx, u.Tx, "SELECT id FROM scheduled_tasks WHERE "+condition+" ORDER BY id FOR UPDATE", args...)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	_, err = u.Tx.ExecContext(u.Ctx, "DELETE FROM scheduled_task_executions WHERE scheduled_task_id=ANY($1)", ids)
	return ids, err
}
