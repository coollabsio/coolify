// Package misc has the live jobs that delete resources and servers, clean up Docker, scan images and manage GitHub runners.
package misc

import (
	"context"
	"database/sql"
	"log"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"github.com/redis/go-redis/v9"
)

func environment(d *live.Deps) *serverstate.Env {
	// The locks of Laravel's cache are on the queue connection, see lock_connection in config/cache.php.
	locks, _ := d.Queue.Redis.(*redis.Client)
	return &serverstate.Env{
		DB: d.DB, Remote: d.Remote, Queue: d.Queue, Write: d.Write, Now: d.Now, Cloud: d.Instance.Cloud,
		Cache: remote.RedisCache{Values: d.Redis, Locks: locks, Prefix: d.CachePrefix},
	}
}

// tell sends a GeneralNotification about a failure to a team. PHP skips it when the resource has no team.
func tell(ctx context.Context, d *live.Deps, team *int64, message string) error {
	if team == nil {
		return nil
	}
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\Internal\GeneralNotification`, Args: handoff.Args{
		"notifiable": handoff.Model("Team", *team), "message": message, "success": false}})
}

// stamp is the form in which Eloquent stores the current time.
func stamp(d *live.Deps) string { return d.Now().UTC().Format(time.DateTime) }

// run sends commands to a server. PHP ignores their errors with ignore.
func run(ctx context.Context, d *live.Deps, s *stopping.Server, ignore bool, commands ...string) (string, error) {
	out, err := d.Remote.Run(ctx, s.Server.Server, commands, remote.Opts{IgnoreErrors: ignore})
	return out.Text, err
}

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// column reads one column of every row.
func column[T any](ctx context.Context, db querier, query string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		var value T
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func warn(format string, args ...any) { log.Printf("misc: "+format, args...) }
