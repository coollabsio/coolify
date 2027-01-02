// Package notificationchannels has the rules for notification channels that the API and the pages share.
package notificationchannels

import "app/internal/apiwrite"

// Requirement gives the error for a missing field of an enabled channel, or an empty text for an optional field.
func Requirement(column string) string {
	switch column {
	case "discord_webhook_url":
		return "Discord Webhook URL is required."
	case "telegram_token":
		return "Telegram Token is required."
	case "telegram_chat_id":
		return "Telegram Chat ID is required."
	case "slack_webhook_url":
		return "Slack Webhook URL is required."
	case "pushover_user_key":
		return "Pushover User Key is required."
	case "pushover_api_token":
		return "Pushover API Token is required."
	case "ntfy_url":
		return "Ntfy Server URL is required."
	case "ntfy_topic":
		return "Ntfy Topic is required."
	case "gotify_url":
		return "Gotify Server URL is required."
	case "gotify_token":
		return "Gotify Application Token is required."
	case "webhook_url":
		return "Webhook URL is required."
	}
	return ""
}

// ClearUnusedNtfy removes credentials that the selected login method does not use.
func ClearUnusedNtfy(settings *apiwrite.Record) error {
	method := settings.Text("ntfy_auth_method")
	for _, name := range []string{"ntfy_token", "ntfy_username", "ntfy_password"} {
		if name == "ntfy_token" && method == "token" || name != "ntfy_token" && method == "basic" {
			continue
		}
		if err := settings.Set(name, nil); err != nil {
			return err
		}
	}
	return nil
}
