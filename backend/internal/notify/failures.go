package notify

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/models"
)

const failureThreshold = 3

// channels has the settings that count failures, by channel name in lower case.
var channels = map[string]struct {
	label   string
	enabled []string // The columns that turn the channel on.
}{
	"discord":  {"Discord", []string{"discord_enabled"}},
	"email":    {"Email", []string{"smtp_enabled", "resend_enabled"}},
	"gotify":   {"Gotify", []string{"gotify_enabled"}},
	"pushover": {"Pushover", []string{"pushover_enabled"}},
	"slack":    {"Slack", []string{"slack_enabled"}},
	"telegram": {"Telegram", []string{"telegram_enabled"}},
	"webhook":  {"Webhook", []string{"webhook_enabled"}},
}

func settingsKind(channel string) string { return channel + "_notification_settings" }

// RecordSuccess is recordDeliverySuccess() of TracksDeliveryFailures.
func RecordSuccess(ctx context.Context, d *live.Deps, channel string, id int64) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := u.Load(settingsKind(channel), "id=$1", id)
		if err != nil || settings == nil || apiwrite.Int(settings.Raw("failure_count")) == 0 {
			return err
		}
		if err := settings.Set("failure_count", int64(0)); err != nil {
			return err
		}
		return u.Save(settings)
	})
}

// RecordFailure is recordDeliveryFailure(). The third failure in a row turns the channel off and tells the
// instance admins and the team. reason must not have the response of the provider.
func RecordFailure(ctx context.Context, d *live.Deps, channel string, id int64, reason string) error {
	reason = redact(reason)
	about := channels[channel]
	disabled := false
	var team int64
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := u.Load(settingsKind(channel), "id=$1", id)
		if err != nil || settings == nil {
			return err
		}
		team = apiwrite.Int(settings.Raw("team_id"))
		count := apiwrite.Int(settings.Raw("failure_count")) + 1
		if err := settings.Set("failure_count", count); err != nil {
			return err
		}
		if err := u.Save(settings); err != nil {
			return err
		}
		log.Printf("notify: delivery %d of %s for team %d failed: %s", count, about.label, team, reason)
		enabled := channel == "email" && apiwrite.Bool(settings.Get("use_instance_email_settings"))
		for _, column := range about.enabled {
			enabled = enabled || apiwrite.Bool(settings.Get(column))
		}
		if count < failureThreshold || !enabled {
			return nil
		}
		disabled = true
		for _, column := range about.enabled {
			if err := settings.Set(column, false); err != nil {
				return err
			}
		}
		if err := u.Save(settings); err != nil {
			return err
		}
		return u.Audit("notifications."+channel+".auto_disabled", apiwrite.M("team_id", team, "reason", reason), "warning")
	})
	if err != nil || !disabled {
		return err
	}

	Internal(ctx, d, fmt.Sprintf("%s notifications disabled for team %d after %d failed deliveries.\nReason: %s", about.label, team, failureThreshold, reason))
	if err := mailAdmins(ctx, d, team, about.label, reason); err != nil {
		log.Printf("notify: cannot send the email about the disabled channel: %s", redact(err.Error()))
	}
	if team == 0 {
		return nil
	}
	instance, err := Settings(ctx, d)
	if err != nil {
		return err
	}
	return d.Queue.Push(ctx, handoff.Job{Class: generalNotification, Args: handoff.Args{
		"notifiable": handoff.Model("Team", team), "success": false,
		"message": fmt.Sprintf("%s notifications were disabled after %d failed deliveries in a row.\nReason: %s\nPlease fix the settings and enable %s notifications again: %s/notifications/%s",
			about.label, failureThreshold, reason, about.label, BaseURL(instance), channel),
	}})
}

// redact is remove_iip().
func redact(text string) string { return remote.Redact(text, nil, nil) }

const generalNotification = `App\Notifications\Internal\GeneralNotification`

// Internal is send_internal_notification(). It ignores its own errors.
func Internal(ctx context.Context, d *live.Deps, message string) {
	if found, err := models.Exists[models.Team](d.Write.Context(ctx), "id=0"); err != nil || !found {
		return
	}
	if d.Queue.Push(context.WithoutCancel(ctx), handoff.Job{Class: generalNotification, Args: handoff.Args{"notifiable": handoff.Model("Team", 0), "message": message}}) != nil {
		log.Print("notify: cannot queue an internal notification")
	}
}

func mailAdmins(ctx context.Context, d *live.Deps, team int64, channel, reason string) error {
	instance, err := Settings(ctx, d)
	if err != nil || Provider(instance.ResendEnabled, instance.SMTPEnabled) == "" {
		return err
	}
	addresses, err := emails(ctx, d.DB, "SELECT u.email FROM users u JOIN team_user m ON m.user_id = u.id WHERE m.team_id = $1 AND m.role IN ('admin', 'owner') ORDER BY u.id", team)
	if err != nil {
		return err
	}
	mail := email("Coolify: "+channel+" notifications were disabled", "notification-channel-disabled",
		"channel", channel, "failures", failureThreshold, "reason", reason, "url", BaseURL(instance)+"/notifications/"+strings.ToLower(channel))
	for _, address := range addresses {
		if err := SendInstance(ctx, d, instance, mail, true, address, ""); err != nil {
			return err
		}
	}
	return nil
}

func emails(ctx context.Context, db *sql.DB, query string, args ...any) (list []string, err error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return nil, err
		}
		list = append(list, email)
	}
	return list, rows.Err()
}
