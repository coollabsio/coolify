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
	"sync"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/schedule"
	"app/internal/serverstate"
	"app/models"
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

func teamName(ctx context.Context, d *live.Deps, id int64) (string, error) {
	return models.Value[models.Team, string](d.Write.Context(ctx), "name", "id=$1", id)
}

// deleteRow deletes nothing when the row is gone.
func deleteRow[T models.Model](ctx context.Context, d *live.Deps, id int64) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		row, err := models.Load[T](u.Ctx, "id = $1", id)
		if err != nil || row == nil {
			return err
		}
		return models.Delete(u.Ctx, row)
	})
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

// newRedactor reads the secrets of the resource for the first text. When it cannot, it hides the whole text.
func newRedactor(ctx context.Context, d *live.Deps, model string, id int64) redactor {
	if model == "" {
		return redaction.Secrets{}.Redact
	}
	secrets := sync.OnceValues(func() (redaction.Secrets, error) {
		return redaction.LogSecrets(ctx, d.Write, model, id, redaction.LogOptions{})
	})
	return func(text string) string {
		known, err := secrets()
		if err != nil {
			return redacted
		}
		return known.Redact(text)
	}
}

// movedToOtherNode is HorizonNodeDrainer::wasMoved().
func movedToOtherNode(ctx context.Context, d *live.Deps, kind string, id int64) bool {
	host, err := os.Hostname()
	if err != nil {
		return false
	}
	_, found, err := cache(d).Get(ctx, movedKey(host, kind, id))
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
	port := cmp.Or(config.Get().Port, "8000")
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
	return cmp.Or(config.Get().App.URL, "http://localhost"), nil
}

func development() bool { return config.Get().Local() }
