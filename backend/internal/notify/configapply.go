package notify

import (
	"fmt"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

func init() {
	class(`ProjectConfig\ConfigApplyFailed`, configApplyFailed)
	class(`ProjectConfig\ConfigApprovalNeeded`, configApprovalNeeded)
}

func configApplyFailed(b *builder) *Notification {
	revision := arg[models.EnvironmentConfigRevision](b, "revision")
	message := "The apply failed."
	if revision.Error != nil {
		message = *revision.Error
	}
	return configMessage(b, revision, "coolify.json was not applied", message, "project_config_failed", true)
}

func configApprovalNeeded(b *builder) *Notification {
	revision := arg[models.EnvironmentConfigRevision](b, "revision")
	var changes []any
	if plan, ok := revision.Plan.Decode().(*apiwrite.Map); ok && plan != nil {
		changes = phpvalue.Items(plan.Get("changes"))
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

func configMessage(b *builder, revision *models.EnvironmentConfigRevision, title, message, event string, isError bool) *Notification {
	at := &subject{}
	if from := first[models.EnvironmentConfigLink](b, "id=$1", revision.LinkID); from != nil {
		at.environment = first[models.Environment](b, "id=$1", from.EnvironmentID)
	}
	at.project = first[models.Project](b, "id=$1", at.environment.ProjectID)
	project, environment, url := at.project.Name, at.environment.Name, at.environmentURL(b.base)+"/configuration"
	commit := phpvalue.OrEmpty(revision.CommitSha)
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
		"revision_uuid", revision.UUID, "commit_sha", revision.CommitSha, "details", message, "url", url)
	n.mail = actionMail("Coolify: "+title+" - "+project+" / "+environment, summary, "Open the Configuration tab", url, fmt.Sprint(b.d.Now().Year()))
	return n
}
