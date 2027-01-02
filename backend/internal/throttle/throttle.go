// Package throttle ports App\Models\NotificationThrottle and the check for the
// notification channels of a team.
package throttle

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"app/internal/sqltext"
)

// Execer is a *sqltext.DB or *sqltext.Tx.
type Execer interface {
	ExecContext(ctx context.Context, query sqltext.SQL, args ...any) (sql.Result, error)
}

// Subject is the record that a notification is about. Model is its class below App\Models.
type Subject struct {
	Model string
	ID    int64
}

func (s Subject) morph() string { return `App\Models\` + s.Model }

// Claim is NotificationThrottle::claim(): it reserves the right to send a
// notification. A claim from before the given time is renewed. With a nil time
// the notification goes out only once until Release.
func Claim(ctx context.Context, db Execer, s Subject, notification string, now time.Time, before *time.Time) (bool, error) {
	at := now.UTC().Format(time.DateTime)
	if before != nil {
		n, err := affected(db.ExecContext(ctx, `UPDATE notification_throttles SET sent_at = $1
			WHERE notifiable_type = $2 AND notifiable_id = $3 AND notification = $4 AND sent_at < $5`,
			at, s.morph(), s.ID, notification, before.UTC().Format(time.DateTime)))
		if n == 1 || err != nil {
			return n == 1, err
		}
	}
	n, err := affected(db.ExecContext(ctx, `INSERT INTO notification_throttles (notifiable_type, notifiable_id, notification, sent_at)
		VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, s.morph(), s.ID, notification, at))
	return n == 1, err
}

// Release is NotificationThrottle::release(). It reports whether the notification was sent.
func Release(ctx context.Context, db Execer, s Subject, notification string) (bool, error) {
	n, err := affected(db.ExecContext(ctx, `DELETE FROM notification_throttles WHERE notifiable_type = $1 AND notifiable_id = $2 AND notification = $3`,
		s.morph(), s.ID, notification))
	return n > 0, err
}

// SendOnce is NotificationThrottle::sendOnce(): a failed send gives the claim back.
func SendOnce(ctx context.Context, db Execer, s Subject, notification string, now time.Time, before *time.Time, send func() error) error {
	claimed, err := Claim(ctx, db, s, notification, now, before)
	if err != nil || !claimed {
		return err
	}
	if err := send(); err != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, releaseErr := Release(ctx, db, s, notification); releaseErr != nil {
			return fmt.Errorf("%w; the throttle stays: %w", err, releaseErr)
		}
		return err
	}
	return nil
}

func affected(result sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// isEnabled() of each notification settings model.
var channels = map[string]sqltext.SQL{
	"email": "resend_enabled OR smtp_enabled OR use_instance_email_settings", "discord": "discord_enabled", "telegram": "telegram_enabled",
	"slack": "slack_enabled", "pushover": "pushover_enabled", "webhook": "webhook_enabled", "ntfy": "ntfy_enabled", "gotify": "gotify_enabled",
}

// HasChannel tells whether getEnabledChannels($event) of a team is not empty.
func HasChannel(ctx context.Context, db interface {
	QueryRowContext(ctx context.Context, query sqltext.SQL, args ...any) *sql.Row
}, team int64, event string) (found bool, err error) {
	var parts []sqltext.SQL
	for channel, enabled := range channels {
		parts = append(parts, `EXISTS (SELECT 1 FROM `+sqltext.Name(channel)+`_notification_settings WHERE team_id = $1 AND (`+enabled+`) AND `+sqltext.Name(event)+`_`+sqltext.Name(channel)+`_notifications)`)
	}
	err = db.QueryRowContext(ctx, "SELECT "+sqltext.Join(parts, " OR "), team).Scan(&found)
	return found, err
}
