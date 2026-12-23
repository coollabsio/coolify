// Package maintenance compares the daily scheduled delivery cleanup with PHP.
// Its ownership table exists only in isolated test schemas.
package maintenance

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

const task = "cleanup:scheduled-job-occurrences"

var schemaName = regexp.MustCompile("^laravel_go_[a-f0-9]{16}$")
var errUnsafe = errors.New("expected isolated PostgreSQL fixture")

type Result struct {
	Ran     bool  `json:"ran"`
	Failed  int64 `json:"failed"`
	Deleted int64 `json:"deleted"`
}

// Tick uses the same 04:00 UTC minute as Console/Kernel.php. No catch-up.
func Tick(ctx context.Context, dsn, schema string, now time.Time) (Result, error) {
	if dsn == "" || !schemaName.MatchString(schema) {
		return Result{}, errUnsafe
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Host != "127.0.0.1" || cfg.Database != "coolify_testing" || len(cfg.Fallbacks) > 0 {
		return Result{}, errUnsafe
	}
	cfg.RuntimeParams["search_path"] = schema
	cfg.RuntimeParams["timezone"] = "UTC"
	now = now.UTC().Truncate(time.Second)
	tick := now.Truncate(time.Minute)
	if now.Hour() != 4 || now.Minute() != 0 {
		return Result{}, nil
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return Result{}, err
	}
	defer conn.Close(context.Background())
	var result Result
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		var isolated bool
		if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing' AND current_schema()=$1`, schema).Scan(&isolated); err != nil || !isolated {
			return errUnsafe
		}
		// Concurrent workers skip a held lock. A commit records the occurrence,
		// while cancellation releases the lock and makes the tick eligible again.
		var last *time.Time
		err := tx.QueryRow(ctx, `SELECT last_run_at FROM maintenance_pilot WHERE task=$1 AND owner='go' FOR UPDATE SKIP LOCKED`, task).Scan(&last)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if last != nil && !last.Before(tick) {
			return nil
		}
		updated, err := tx.Exec(ctx, `
            UPDATE scheduled_job_deliveries SET status='failed', updated_at=$1
            WHERE status='claimed' AND updated_at < $2`, now, now.AddDate(0, 0, -2))
		if err != nil {
			return err
		}
		result.Failed = updated.RowsAffected()
		for {
			deleted, err := tx.Exec(ctx, `
                DELETE FROM scheduled_job_deliveries WHERE id IN (
                    SELECT id FROM scheduled_job_deliveries WHERE status IN ('failed','skipped') AND created_at < $1
                    ORDER BY id LIMIT 100 FOR UPDATE
                )`, now.AddDate(0, 0, -30))
			if err != nil {
				return err
			}
			result.Deleted += deleted.RowsAffected()
			if deleted.RowsAffected() < 100 {
				break
			}
		}
		_, err = tx.Exec(ctx, `UPDATE maintenance_pilot SET last_run_at=$1 WHERE task=$2`, tick, task)
		result.Ran = err == nil
		return err
	})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}
