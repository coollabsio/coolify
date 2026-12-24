package webnotifications

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webform"
)

type event struct{ key, label string }

type group struct {
	name   string
	events []event
}

// groups is NotificationPage::EVENT_GROUPS.
var groups = []group{
	{"Deployments", []event{{"deploymentSuccess", "Deployment success"}, {"deploymentFailure", "Deployment failure"}}},
	{"Resources", []event{{"statusChange", "Resource status changes"}, {"restartLimitReached", "Restart limit reached"}, {"imageVulnerabilities", "Image vulnerabilities"}}},
	{"Backups", []event{{"backupSuccess", "Backup success"}, {"backupFailure", "Backup failure"}}},
	{"Scheduled tasks", []event{{"scheduledTaskSuccess", "Scheduled task success"}, {"scheduledTaskFailure", "Scheduled task failure"}}},
	{"Servers", []event{
		{"dockerCleanupSuccess", "Docker cleanup success"}, {"dockerCleanupFailure", "Docker cleanup failure"}, {"serverDiskUsage", "Disk usage warning"},
		{"serverReachable", "Server reachable"}, {"serverUnreachable", "Server unreachable"}, {"serverPatch", "Server patching"},
		{"serverAutoUpdate", "Automatic security updates"}, {"traefikOutdated", "Traefik proxy outdated"},
	}},
}

func upper(text string) string { return strings.ToUpper(text[:1]) + text[1:] }

// column is the column of a field of the form: discordWebhookUrl is discord_webhook_url.
func column(property string) string {
	var out strings.Builder
	for _, r := range property {
		if r >= 'A' && r <= 'Z' {
			out.WriteByte('_')
			r += 'a' - 'A'
		}
		out.WriteRune(r)
	}
	return out.String()
}

func eventProperty(key, channel string) string { return key + upper(channel) + "Notifications" }

func eventProperties(channel string) []string {
	var out []string
	for _, group := range groups {
		for _, event := range group.events {
			out = append(out, eventProperty(event.key, channel))
		}
	}
	return out
}

func eventItem(event event, channel string, enabled any) inertia.Props {
	return inertia.P("key", event.key, "property", eventProperty(event.key, channel), "label", event.label, "enabled", apiwrite.Bool(enabled))
}

func eventGroups(settings *apiwrite.Record, channel string) []any {
	out := []any{}
	for _, group := range groups {
		events := []any{}
		for _, event := range group.events {
			events = append(events, eventItem(event, channel, settings.Get(column(eventProperty(event.key, channel)))))
		}
		out = append(out, inertia.P("id", channel+"-"+strings.ReplaceAll(strings.ToLower(group.name), " ", "-")+"-events", "label", group.name, "events", events))
	}
	return out
}

// searchItems are the pages for the command palette.
func searchItems(c *webauth.Context) ([]inertia.Props, error) {
	links := []webform.Link{}
	for _, name := range []string{"email", "discord", "telegram", "slack", "pushover", "ntfy", "gotify", "webhook"} {
		links = append(links, webform.Link{Label: upper(name), Route: "notifications." + name})
	}
	return webform.SearchItems(c, "Notifications", links)
}
