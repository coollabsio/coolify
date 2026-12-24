package cleanup

import (
	"cmp"
	"context"
	"os"
	"strconv"
	"time"

	"app/internal/live"
)

const (
	batch    = 1000 // Rows of one DELETE, so that a large table is not locked for long.
	keepDays = 60
	datetime = "2006-01-02 15:04:05"
)

func deleteOlder(ctx context.Context, d *live.Deps, table, column string, than any, constraint string) error {
	for {
		result, err := d.DB.ExecContext(ctx, "DELETE FROM "+table+" WHERE ctid IN (SELECT ctid FROM "+table+" WHERE "+column+" < $1"+constraint+" LIMIT $2)", than, batch)
		if err != nil {
			return err
		}
		if deleted, err := result.RowsAffected(); err != nil || deleted == 0 {
			return err
		}
	}
}

// Database is cleanup:database --yes.
func Database(ctx context.Context, d *live.Deps) error {
	now := d.Now().UTC()
	days := func(n int) string { return now.AddDate(0, 0, -n).Format(datetime) }
	lifetime, err := strconv.Atoi(cmp.Or(os.Getenv("SESSION_LIFETIME"), "10080"))
	if err != nil {
		return err
	}
	for _, t := range []struct {
		table, column string
		than          any
		constraint    string
	}{
		{"failed_jobs", "failed_at", days(1), ""},
		{"sessions", "last_activity", now.Add(-time.Duration(lifetime) * time.Minute).Unix(), ""},
		{"activity_log", "created_at", days(keepDays), ""},
		{"audit_events", "created_at", days(90), ""},
		{"application_deployment_queues", "created_at", days(keepDays), ""},
		{"scheduled_task_executions", "created_at", days(keepDays), ""},
		// A stale run that was marked failed keeps its filename, because its partial file or S3 copy can still exist.
		{"scheduled_database_backup_executions", "created_at", days(keepDays), " AND status = 'failed' AND filename IS NULL"},
		{"github_runner_executions", "created_at", days(keepDays), " AND status NOT IN ('queued', 'provisioning', 'idle', 'running')"},
	} {
		if err := deleteOlder(ctx, d, t.table, t.column, t.than, t.constraint); err != nil {
			return err
		}
	}
	return nil
}

// ExpiredTokens is sanctum:prune-expired --hours=1.
func ExpiredTokens(ctx context.Context, d *live.Deps) error {
	_, err := d.DB.ExecContext(ctx, `DELETE FROM personal_access_tokens WHERE expires_at < $1`, d.Now().UTC().Add(-time.Hour).Format(datetime))
	return err
}
