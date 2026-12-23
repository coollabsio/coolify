// Package backups has the live jobs for backups, scheduled tasks and file
// downloads, and the manager that starts them on their schedule.
package backups

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/schedule"
	"app/internal/serverstate"
	"github.com/redis/go-redis/v9"
)

// Redacted is the REDACTED constant of PHP.
const redacted = "<REDACTED>"

func environment(d *live.Deps) *serverstate.Env {
	return &serverstate.Env{DB: d.DB, Cache: cache(d), Remote: d.Remote, Queue: d.Queue, Write: d.Write, Now: d.Now, Cloud: d.Instance.Cloud}
}

func cache(d *live.Deps) remote.RedisCache {
	// The locks of Laravel's cache are on the queue connection.
	locks, _ := d.Queue.Redis.(*redis.Client)
	return remote.RedisCache{Values: d.Redis, Locks: locks, Prefix: d.CachePrefix}
}

func stamp(t time.Time) string { return t.UTC().Format(time.DateTime) }

func event(ctx context.Context, d *live.Deps, class string, team int64) error {
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Events\` + class, Args: handoff.Args{"teamId": team}})
}

// notify is $team?->notify(). PHP finds the channels of the team and claims the throttle.
func notify(ctx context.Context, d *live.Deps, team *int64, class string, args handoff.Args) error {
	if team == nil {
		return nil
	}
	args["notifiable"] = handoff.Model("Team", *team)
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\` + class, Args: args})
}

// findTeam returns nil when the team is gone.
func findTeam(ctx context.Context, db *sql.DB, id sql.NullInt64) (*int64, error) {
	var team int64
	err := db.QueryRowContext(ctx, `SELECT id FROM teams WHERE id = $1`, id).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &team, err
}

// executionID derives a public ID from the job, so that the failed hook finds
// the executions of its own run after a timeout. PHP keeps a random ID in the payload.
func executionID(ctx context.Context, length int) string {
	sum := sha256.Sum256([]byte("execution:" + live.ID(ctx)))
	text := new(big.Int).SetBytes(sum[:]).Text(36)
	return text[len(text)-length:]
}

// reason is the message of the exception that PHP passes to failed(). After a
// timeout only the first of the joined errors is the exception.
func reason(err error) string {
	if joined, ok := err.(interface{ Unwrap() []error }); ok && len(joined.Unwrap()) > 0 {
		err = joined.Unwrap()[0]
	}
	return err.Error()
}

// redactor hides the secrets of a resource in texts.
type redactor func(text string) string

// newRedactor returns live.ErrRunInPHP when only PHP can read the secrets.
func newRedactor(ctx context.Context, d *live.Deps, model string, id int64) (redactor, error) {
	hidden := func(string) string { return redacted }
	if model == "" {
		return redaction.Secrets{}.Redact, nil
	}
	resource, err := redaction.Load(ctx, d.DB, model, id)
	if err != nil {
		return hidden, nil // PHP hides the whole text when it cannot read the secrets.
	}
	secrets, err := resource.LogSecrets()
	if errors.Is(err, redaction.ErrRemoteSecrets) {
		return hidden, live.ErrRunInPHP
	}
	if err != nil {
		return hidden, nil
	}
	return secrets.Redact, nil
}

// movedToOtherNode is HorizonNodeDrainer::wasMoved().
func movedToOtherNode(ctx context.Context, d *live.Deps, kind string, id int64) bool {
	host, err := os.Hostname()
	if err != nil {
		return false
	}
	_, found, err := cache(d).Get(ctx, "horizon-drain:moved:"+host+":"+kind+":"+big.NewInt(id).String())
	return err == nil && found
}

// occurrence has the arguments that all jobs of a schedule share.
type occurrence struct {
	UUID *string `json:"occurrenceUuid"`
}

func dropOccurrence(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args occurrence
	if err := json.Unmarshal(raw, &args); err != nil || args.UUID == nil {
		return err
	}
	return schedule.Deliveries{Deps: d}.Skip(ctx, *args.UUID)
}

// baseURL is base_url().
func baseURL(ctx context.Context, d *live.Deps) (string, error) {
	var fqdn, ipv4, ipv6 sql.NullString
	if err := d.DB.QueryRowContext(ctx, `SELECT fqdn, public_ipv4, public_ipv6 FROM instance_settings WHERE id = 0`).Scan(&fqdn, &ipv4, &ipv6); err != nil {
		return "", err
	}
	port := cmp.Or(os.Getenv("APP_PORT"), "8000")
	switch {
	case fqdn.String != "":
		return fqdn.String, nil
	case ipv4.String != "" && development():
		return "http://localhost:" + port, nil
	case ipv4.String != "":
		return "http://" + ipv4.String + ":" + port, nil
	case ipv6.String != "":
		return "http://[" + ipv6.String + "]:" + port, nil
	}
	return cmp.Or(os.Getenv("APP_URL"), "http://localhost"), nil
}

func development() bool { return os.Getenv("APP_ENV") == "local" }
