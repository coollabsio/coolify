package application

import "app/internal/sqltext"

import "app/internal/apiwrite"

// DeleteTasks deletes the scheduled tasks that match the condition on scheduled_tasks, with their executions.
func DeleteTasks(u *apiwrite.Unit, condition sqltext.SQL, args ...any) error {
	ids, err := apiwrite.DeleteTaskExecutions(u, condition, args...)
	if err != nil || len(ids) == 0 {
		return err
	}
	_, err = u.Tx.ExecContext(u.Ctx, "DELETE FROM scheduled_tasks WHERE id=ANY($1)", ids)
	return err
}
