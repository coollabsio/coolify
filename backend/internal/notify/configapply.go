package notify

import (
	"fmt"
	"strings"

	"app/internal/apiwrite"
	"app/models"
)

func init() {
	class(`ProjectConfig\ConfigApplyFailed`, configApplyFailed)
	class(`ProjectConfig\ConfigApprovalNeeded`, configApprovalNeeded)
}

func configApplyFailed(b *builder) *Notification {
	revision := b.model("revision")
	message := "The apply failed."
	if failure := revision.Get("error"); failure != nil {
		message = apiwrite.String(failure)
	}
	return configMessage(b, revision, "coolify.json was not applied", message, "project_config_failed", true)
}

func configApprovalNeeded(b *builder) *Notification {
	revision := b.model("revision")
	var changes []any
	if plan, ok := revision.Get("plan").(*apiwrite.Map); ok && plan != nil {
		changes = items(plan.Get("changes"))
	}
	var removed []string
	for _, change := range changes {
		if change, ok := change.(*apiwrite.Map); ok && apiwrite.String(change.Get("kind")) == "remove" {
			removed = append(removed, apiwrite.String(change.Get("key")))
		}
	}
	message := sprint("%d change(s) wait for approval.", len(changes))
	if all := strings.Join(removed, ", "); all != "" {
		message += " Removes: " + all + "."
	}
	return configMessage(b, revision, "coolify.json waits for approval", message, "project_config_approval_needed", false)
}

func configMessage(b *builder, revision *apiwrite.Record, title, message, event string, isError bool) *Notification {
	at := &subject{Record: revision}
	if from := first[models.EnvironmentConfigLink](b, "id=$1", revision.Raw("link_id")); from != nil {
		at.environment = b.one("environment", "id=$1", from.EnvironmentID)
	}
	at.project = b.one("project", "id=$1", at.environment.Raw("project_id"))
	project, environment, url := at.project.Text("name"), at.environment.Text("name"), at.environmentURL(b.base)+"/configuration"
	commit := revision.Text("commit_sha")
	summary := project + " / " + environment
	if commit != "" && commit != "0" {
		summary += " (commit " + commit[:min(7, len(commit))] + ")"
	}
	summary += ": " + message
	color, level := DiscordWarning, "warning"
	if isError {
		color, level = DiscordError, "error"
	}
	n := &Notification{event: "project_config"}
	n.alert(color, title, summary+"\n\n[Open in Coolify]("+url+")", title, summary+"\n\n*URL:* "+url)
	n.discord.Critical = isError
	n.cards(title, level, summary, summary, link("Open in Coolify", url))
	n.telegram = "Coolify: " + title + ". " + summary
	n.webhook = apiwrite.M("success", !isError, "message", title, "event", event, "project", project, "environment", environment,
		"revision_uuid", revision.UUID(), "commit_sha", revision.Get("commit_sha"), "details", message, "url", url)
	n.mail = actionMail("Coolify: "+title+" - "+project+" / "+environment, summary, "Open the Configuration tab", url, fmt.Sprint(b.d.Now().Year()))
	return n
}
