package apiwrite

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
}
