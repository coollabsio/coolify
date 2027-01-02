package apiwrite

import (
	"errors"

	"app/internal/config"
)

func init() {
	// Team::booted(). The policies stop a member before this check.
	RegisterHook("team", "updating", func(u *Unit, rec *Record) error {
		if u.actor == nil {
			return nil
		}
		member, err := u.Exists("team_user WHERE team_id=$1 AND user_id=$2 AND role='member'", rec.ID(), u.actor.P.UserID)
		if err == nil && member {
			err = errors.New("You are not allowed to update this team.")
		}
		return err
	})
}

func init() { RegisterHook("team", "created", (*Unit).DefaultNotificationSettings) }

// DefaultNotificationSettings is Team::createDefaultNotificationSettings().
func (u *Unit) DefaultNotificationSettings(team *Record) error {
	for _, channel := range []string{"email", "discord", "slack", "telegram", "pushover", "webhook", "ntfy", "gotify"} {
		fields := M("team_id", team.ID())
		if channel == "email" {
			fields.Set("use_instance_email_settings", config.Get().Local())
		}
		if _, err := u.Create(channel+"_notification_settings", fields); err != nil {
			return err
		}
	}
	return nil
}
