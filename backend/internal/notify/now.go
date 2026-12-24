package notify

import (
	"context"
	"encoding/json"

	"app/internal/handoff"
	"app/internal/live"
)

// now builds a notification that is sent while the user waits.
func now(ctx context.Context, d *live.Deps, team int64, name string, args map[string]any) (*Notification, error) {
	args["notifiable"] = handoff.Model("Team", team)
	encoded, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &raw); err != nil {
		return nil, err
	}
	n, _, err := render(ctx, d, classes[name], raw)
	return n, err
}

// InstanceTestEmail is $team->notifyNow(new TransactionalEmails\Test(...)): a test email with the settings of the instance.
// The error has the text for the user.
func InstanceTestEmail(ctx context.Context, d *live.Deps, team int64, to string, notificationSender bool) error {
	const name = `TransactionalEmails\Test`
	n, err := now(ctx, d, team, name, map[string]any{"emails": to, "isTransactionalEmail": true, "usesNotificationSender": notificationSender})
	if err != nil {
		return err
	}
	return n.sendEmail(live.WithNewID(ctx), d, name, team)
}

// TeamTestEmail is $team->notifyNow(new Test($to, 'email')): a test email with the settings of the team.
func TeamTestEmail(ctx context.Context, d *live.Deps, team int64, to string) error {
	n, err := now(ctx, d, team, "Test", map[string]any{"emails": to, "channel": "email"})
	if err != nil {
		return err
	}
	return n.sendEmail(live.WithNewID(ctx), d, "Test", team)
}

// TelegramTest is the message of a test for Telegram.
func TelegramTest(ctx context.Context, d *live.Deps, team int64) (text string, buttons []Button, err error) {
	n, err := now(ctx, d, team, "Test", map[string]any{"channel": "telegram"})
	if err != nil {
		return "", nil, err
	}
	return n.telegram, list(n.buttons), nil
}
