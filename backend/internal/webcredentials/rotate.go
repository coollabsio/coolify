package webcredentials

import (
	"errors"
	"regexp"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webauth"
)

// rotationKept is RotatePrivateKeyJob::RESULT_TTL_SECONDS.
const rotationKept = 24 * time.Hour

// The reasons why Rotate does not start.
const (
	NoServer = Refusal("No server uses this key.")
	Rotating = Refusal("A rotation of this key is already running.")
)

var rotatedName = regexp.MustCompile(`( \(rotated \d{4}-\d{2}-\d{2}\))+$`)

// Rotate is RotatePrivateKey::handle(): it starts the job that moves the servers of a key to a new key. It returns NoServer
// or Rotating when it does not start.
func Rotate(c *webauth.Context, key *apiwrite.Record, kind string) error {
	store, err := c.App.Write.Cache()
	if err != nil {
		return err
	}
	cache, ok := store.(remote.RedisCache)
	if !ok {
		return errors.New("webcredentials: no Redis cache")
	}
	var used bool
	if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM servers WHERE team_id=$1 AND private_key_id=$2 AND deleted_at IS NULL)`, key.Raw("team_id"), key.ID()).Scan(&used); err != nil {
		return err
	}
	if !used {
		return NoServer
	}
	name := "private-key-rotation:" + key.UUID()
	state, err := cache.GetValue(c, name)
	if err != nil {
		return err
	}
	if status, _ := state.Get("status").Str(); status == "running" {
		started, _ := state.Get("started_at").Str()
		if at, ok := phptime.Parse(started); !ok || c.App.Now().Add(-time.Hour).Before(at) {
			return Rotating
		}
	}

	// A second run reuses the new key of the previous one, so servers that already moved stay on it.
	var replacement *apiwrite.Record
	if id, ok := state.Get("new_private_key_id").Integer(); ok {
		err := c.Write(func(u *apiwrite.Unit) (err error) {
			replacement, err = u.Load("private_key", "team_id=$1 AND id=$2", key.Raw("team_id"), id)
			return err
		})
		if err != nil {
			return err
		}
	}
	if replacement == nil {
		if replacement, err = newKeyFor(c, key, kind); err != nil {
			return err
		}
	}
	err = cache.PutValue(c, name, apiwrite.M("status", "running", "started_at", c.App.Now().UTC().Format("2006-01-02T15:04:05-07:00"),
		"new_private_key_id", replacement.ID(), "servers", []any{}), rotationKept)
	if err != nil {
		return err
	}
	return c.Write(func(u *apiwrite.Unit) error {
		u.Dispatch(handoff.Job{Class: `App\Jobs\RotatePrivateKeyJob`, Args: handoff.Args{"oldPrivateKeyId": key.ID(), "newPrivateKeyId": replacement.ID(), "startedByUserId": c.User.ID}})
		return u.Audit("ui.private_key.rotation_started", apiwrite.M("team_id", key.Raw("team_id"), "private_key_uuid", key.UUID(), "private_key_name", key.Get("name"),
			"new_private_key_uuid", replacement.UUID()))
	})
}

// KeyFormProps is PrivateKeyController::createProps(): the "Add manually" form.
func KeyFormProps(c *webauth.Context) inertia.Props {
	return inertia.P("teamId", c.Team.ID, "url", c.Path("security.private-key.store"), "inspectUrl", c.Path("security.private-key.inspect"),
		"generateUrl", c.Path("security.private-key.generate"), "cleanupUrl", c.Path("security.private-key.cleanup"))
}

func newKeyFor(c *webauth.Context, key *apiwrite.Record, kind string) (*apiwrite.Record, error) {
	_, private, err := newPair(c, kind)
	if err != nil {
		return nil, err
	}
	base := rotatedName.ReplaceAllString(key.Text("name"), "")
	return store(c, apiwrite.M("name", phpvalue.Limit(base, 200)+" (rotated "+c.App.Now().UTC().Format(time.DateOnly)+")",
		"description", key.Get("description"), "private_key", private, "team_id", key.Raw("team_id")))
}
