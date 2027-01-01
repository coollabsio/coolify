package cleanup

import (
	"context"
	"time"

	"app/internal/config"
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
	return DatabaseWith(ctx, d, DatabaseOptions{Delete: true, KeepDays: keepDays})
}

// DatabaseOptions are the options of cleanup:database. Found gets the number of old rows of each table.
type DatabaseOptions struct {
	Delete   bool
	KeepDays int
	Found    func(table string, rows int64)
}

func DatabaseWith(ctx context.Context, d *live.Deps, o DatabaseOptions) error {
	now := d.Now().UTC()
	days := func(n int) string { return now.AddDate(0, 0, -n).Format(datetime) }
	settings := config.Get()
	if err := settings.Err("session"); err != nil {
		return err
	}
	for _, t := range []struct {
		table, column string
		than          any
		constraint    string
	}{
		{"failed_jobs", "failed_at", days(1), ""},
		{"sessions", "last_activity", now.Add(-settings.Session.Lifetime).Unix(), ""},
		{"activity_log", "created_at", days(o.KeepDays), ""},
		{"audit_events", "created_at", days(90), ""},
		{"application_deployment_queues", "created_at", days(o.KeepDays), ""},
		{"scheduled_task_executions", "created_at", days(o.KeepDays), ""},
		// A stale run that was marked failed keeps its filename, because its partial file or S3 copy can still exist.
		{"scheduled_database_backup_executions", "created_at", days(o.KeepDays), " AND status = 'failed' AND filename IS NULL"},
		{"github_runner_executions", "created_at", days(o.KeepDays), " AND status NOT IN ('queued', 'provisioning', 'idle', 'running')"},
	} {
		if o.Found != nil {
			var rows int64
			if err := d.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+t.table+" WHERE "+t.column+" < $1"+t.constraint, t.than).Scan(&rows); err != nil {
				return err
			}
			o.Found(t.table, rows)
		}
		if !o.Delete {
			continue
		}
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

// NodeOperations deletes the rows of ended commands. Nodes get the checks in the list every few minutes, so their rows stay only a day.
func NodeOperations(ctx context.Context, d *live.Deps) error {
	settings := config.Get().Nodes
	for _, old := range []struct {
		keep  time.Duration
		where string
	}{
		{24 * time.Hour, ` AND status='succeeded' AND command_type IN ('container.list.v1','discovery.corrosion.endpoints.reconcile.v1',
 'discovery.corrosion.inspect.v1','network.firewall.inspect.v1','network.wireguard.inspect.v1','system.info.v1','system.ping.v1')`},
		{settings.KeepSucceeded, " AND status='succeeded'"},
		{settings.KeepFailed, " AND status IN ('failed','timed_out','cancelled')"},
	} {
		if err := deleteOlder(ctx, d, "node_operations", "completed_at", d.Now().UTC().Add(-old.keep).Format(datetime), old.where); err != nil {
			return err
		}
	}
	return nil
}
