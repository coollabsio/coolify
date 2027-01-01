package application

import "app/internal/apiwrite"

func init() {
	apiwrite.RegisterHook("scheduled_task", "deleting", func(u *apiwrite.Unit, task *apiwrite.Record) error {
		return deleteTaskExecutions(u, "id=$1", task.ID())
	})
}

// DeleteTasks deletes the scheduled tasks that match the condition on scheduled_tasks, with their executions.
func DeleteTasks(u *apiwrite.Unit, condition string, args ...any) error {
	if err := deleteTaskExecutions(u, condition, args...); err != nil {
		return err
	}
	_, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM scheduled_tasks WHERE "+condition, args...)
	return err
}

// deleteTaskExecutions deletes the executions, which have no foreign key. It locks the tasks first, so that a job that starts now cannot
// add an execution to a deleted task.
func deleteTaskExecutions(u *apiwrite.Unit, condition string, args ...any) error {
	for _, query := range []string{
		"SELECT id FROM scheduled_tasks WHERE " + condition + " FOR UPDATE",
		"DELETE FROM scheduled_task_executions WHERE scheduled_task_id IN (SELECT id FROM scheduled_tasks WHERE " + condition + ")",
	} {
		if _, err := u.Tx.ExecContext(u.Ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}
