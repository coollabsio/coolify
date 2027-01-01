package notify

import (
	"app/internal/apiwrite"
	"app/models"
)

func init() {
	class(`ScheduledTask\TaskFailed`, taskFailed)
	class(`ScheduledTask\TaskSuccess`, taskSuccess)
}

type task struct {
	*models.ScheduledTask
	about     *subject
	name, url string
}

func (b *builder) task() task {
	t := task{ScheduledTask: arg[models.ScheduledTask](b, "task")}
	t.name = t.Name
	if id := t.ApplicationID; id != nil {
		t.about = b.place(b.one("application", "id=$1", *id))
	}
	if id := t.ServiceID; t.about == nil && id != nil {
		t.about = b.place(b.one("service", "id=$1", *id))
	}
	if t.about != nil {
		t.url = t.about.page(b.base) + "/tasks/" + t.UUID
	} else if id := t.NodeWorkloadID; id != nil {
		if place := b.place(b.one("node_workload", "id=$1", *id)); place != nil {
			t.url = place.page(b.base) + "/scheduled-tasks?task_uuid=" + t.UUID
		}
	}
	return t
}

func (t task) finish(n *Notification) {
	n.about, n.ability = t.about, "update"
	// PHP never sends the button to Telegram.
	n.buttons = nil
	if t.about != nil {
		n.webhook.Set(t.about.kind()+"_uuid", t.about.id())
	}
	if t.url != "" {
		n.field("Scheduled task", "[Link]("+t.url+")")
		n.slack.Description += "\n\n*Task URL:* " + t.url
		n.webhook.Set("url", t.url)
	}
}

func taskFailed(b *builder) *Notification {
	t, output, disabled := b.task(), b.text("output"), b.flag("disabled", false)
	n := &Notification{event: "scheduled_task_failure", thread: "scheduled_task_failure", throttled: throttleOf[models.ScheduledTask](t.ID), minutes: reminderMinutes}
	failures := t.ConsecutiveFailures
	title, name, event := "Scheduled task ("+t.name+") failed.", "Scheduled task failed", "task_failed"
	summary := reminderOfTask
	if since := stamp(t.FailingSince); failures > 1 && since != "" {
		summary = sprint("It failed %d times in a row since %s UTC. ", failures, since) + summary
	}
	if disabled {
		n.throttled = nil
		title, name, event = "Scheduled task ("+t.name+") was disabled because it keeps failing.", "Scheduled task disabled", "task_disabled"
		summary = "Disabled automatically."
		if t.DisabledReason != nil {
			summary = *t.DisabledReason
		}
		summary += " Fix the task, then enable it again."
	}
	slack, html, plain := title+"\n\n"+summary, title+"<br/>"+summary+"<br/>", "Scheduled task ("+t.name+") failed"
	if output != "" && output != "0" {
		slack += "\n\n*Error Output:* " + output
		html += "<br/><b>Error Output:</b>" + output
		plain += "\n\nError Output: " + output
	}
	n.alert(DiscordError, ":cross_mark: "+name, title+"\n\n"+summary, name, slack)
	n.cards("Scheduled task failed", "error", html, plain, links(pageOfTask, t.url)...)
	n.pushover.Title = name
	n.telegram = "Coolify: " + title + "\n\n" + summary + "\n\nOutput: " + output
	n.webhook = apiwrite.M("success", false, "message", name, "event", event, "task_name", t.name, "task_uuid", t.UUID, "output", output, "consecutive_failures", failures)
	t.finish(n)
	result := func(output any) Mail {
		return email("Coolify: [ACTION REQUIRED] "+title, "scheduled-task-failed", "task_name", t.name, "url", t.url, "output", output, "title", title, "summary", summary)
	}
	n.mail = result(output)
	reduced := result(nil)
	n.reduced = &reduced
	return n
}

const reminderOfTask = reminder + " After 10 failures in a row over more than 24 hours, Coolify disables the task."

func taskSuccess(b *builder) *Notification {
	t, output := b.task(), b.text("output")
	n := &Notification{event: "scheduled_task_success", thread: "scheduled_task_success"}
	const title = "Scheduled task succeeded"
	text := "Scheduled task (" + t.name + ") succeeded."
	n.alert(DiscordSuccess, ":white_check_mark: "+title, text, title, text)
	n.cards(title, "success", "Coolify: "+text, "Coolify: "+text, links(pageOfTask, t.url)...)
	n.telegram = "Coolify: " + text
	n.webhook = apiwrite.M("success", true, "message", title, "event", "task_success", "task_name", t.name, "task_uuid", t.UUID, "output", output)
	t.finish(n)
	result := func(output any) Mail {
		return email("Coolify: "+text, "scheduled-task-success", "task_name", t.name, "url", t.url, "output", output)
	}
	n.mail = result(output)
	reduced := result(nil)
	n.reduced = &reduced
	return n
}
