package serverstate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/handoff"
)

// Throttle is NotificationThrottle::claim(): it reserves the right to send a notification for a server. With
// before, a claim from an earlier time is renewed.
func (e *Env) Throttle(ctx context.Context, server int64, notification string, before *time.Time) (bool, error) {
	name := `App\Notifications\` + notification
	if before != nil {
		result, err := e.DB.ExecContext(ctx, `UPDATE notification_throttles SET sent_at = $3 WHERE notifiable_type = 'App\Models\Server' AND notifiable_id = $1
			AND notification = $2 AND sent_at < $4`, server, name, e.stamp(), before.UTC().Format(time.DateTime))
		if err != nil {
			return false, err
		}
		if n, _ := result.RowsAffected(); n == 1 {
			return true, nil
		}
	}
	result, err := e.DB.ExecContext(ctx, `INSERT INTO notification_throttles (notifiable_type, notifiable_id, notification, sent_at)
		VALUES ('App\Models\Server', $1, $2, $3) ON CONFLICT DO NOTHING`, server, name, e.stamp())
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// Unthrottle is NotificationThrottle::release(). It reports whether the notification was sent before.
func (e *Env) Unthrottle(ctx context.Context, server int64, notification string) (bool, error) {
	result, err := e.DB.ExecContext(ctx, `DELETE FROM notification_throttles WHERE notifiable_type = 'App\Models\Server' AND notifiable_id = $1 AND notification = $2`,
		server, `App\Notifications\`+notification)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// Throttled is NotificationThrottle::wasSent().
func (e *Env) Throttled(ctx context.Context, server int64, notification string) (found bool, err error) {
	err = e.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM notification_throttles WHERE notifiable_type = 'App\Models\Server' AND notifiable_id = $1 AND notification = $2)`,
		server, `App\Notifications\`+notification).Scan(&found)
	return found, err
}

// channelEnabled holds isEnabled() of each notification settings model.
var channelEnabled = map[string]string{
	"email": "COALESCE(resend_enabled OR smtp_enabled OR use_instance_email_settings, false)", "discord": "discord_enabled", "telegram": "telegram_enabled",
	"slack": "slack_enabled", "pushover": "pushover_enabled", "webhook": "webhook_enabled", "ntfy": "ntfy_enabled", "gotify": "gotify_enabled",
}

// HasChannel tells whether getEnabledChannels() of the team gives a channel for an event such as server_unreachable.
func (e *Env) HasChannel(ctx context.Context, team int64, event string) (found bool, err error) {
	var parts []string
	for channel, enabled := range channelEnabled {
		parts = append(parts, fmt.Sprintf(`EXISTS (SELECT 1 FROM %s_notification_settings WHERE team_id = $1 AND %s AND %s_%[1]s_notifications)`, channel, enabled, event))
	}
	err = e.DB.QueryRowContext(ctx, "SELECT "+strings.Join(parts, " OR "), team).Scan(&found)
	return found, err
}

// UnreachableThreshold is ServerConnectionCheckJob::UNREACHABLE_THRESHOLD.
const UnreachableThreshold = 2

// ReachabilityChanged is the event of the same name: it reads the server again and tells the team when the server
// became unreachable, or reachable after such a notification.
func (e *Env) ReachabilityChanged(ctx context.Context, server int64) error {
	var team, failures int64
	var reachable bool
	err := e.DB.QueryRowContext(ctx, `SELECT s.team_id, s.unreachable_count, t.is_reachable FROM servers s JOIN server_settings t ON t.server_id = s.id
		WHERE s.id = $1 ORDER BY t.id LIMIT 1`, server).Scan(&team, &failures, &reachable)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	args := handoff.Args{"server": handoff.Model("Server", server)}
	if reachable {
		if sent, err := e.Unthrottle(ctx, server, `Server\Unreachable`); err != nil || !sent {
			return err
		}
		return e.Notify(ctx, team, `Server\Reachable`, args)
	}
	if failures < UnreachableThreshold {
		return nil
	}
	if enabled, err := e.HasChannel(ctx, team, "server_unreachable"); err != nil || !enabled {
		return err
	}
	if claimed, err := e.Throttle(ctx, server, `Server\Unreachable`, nil); err != nil || !claimed {
		return err
	}
	if err := e.Notify(ctx, team, `Server\Unreachable`, args); err != nil {
		_, releaseErr := e.Unthrottle(context.WithoutCancel(ctx), server, `Server\Unreachable`)
		return errors.Join(err, releaseErr)
	}
	return nil
}
