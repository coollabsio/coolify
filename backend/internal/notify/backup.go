package notify

import (
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

func init() {
	class(`Database\BackupFailed`, backupFailed)
	class(`Database\BackupMissing`, backupMissing)
	class(`Database\BackupSuccess`, backupSuccess)
	class(`Database\BackupSuccessWithS3Warning`, backupUploadFailed)
	class(`VolumeBackup\BackupFailed`, volumeBackupFailed)
	class(`VolumeBackup\BackupMissing`, volumeBackupMissing)
	class(`VolumeBackup\BackupSuccess`, volumeBackupSuccess)
	class(`VolumeBackup\RecoveryFailed`, volumeRecoveryFailed)
}

const (
	reminder        = "While it keeps failing, you get at most one notification each day."
	reminderMinutes = 24 * 60
)

type databaseBackup struct {
	*subject
	backup                            *models.ScheduledDatabaseBackup
	name, kind, frequency             string
	trigger, triggerLabel, about, url string
	kindValue                         any
}

func (b *builder) databaseBackup() databaseBackup {
	d := databaseBackup{subject: b.subject("database"), backup: arg[models.ScheduledDatabaseBackup](b, "backup"), kind: b.text("database_name"), trigger: b.text("trigger")}
	d.name, d.frequency = d.Text("name"), d.backup.Frequency
	if d.trigger == "" {
		d.trigger = "scheduled"
	}
	if raw, found := b.args["database_name"]; found && string(raw) != "null" {
		d.kindValue = d.kind
	}
	d.triggerLabel = map[string]string{"scheduled": "Scheduled", "manual": "Manual", "before_update": "Before Coolify update"}[d.trigger]
	d.about = sprint("Database backup for %s (db:%s)", d.name, d.kind)
	// route() uses APP_URL, not the domain of the instance.
	switch {
	case d.ID() == 0 && d.owner == nil:
		d.url = AppURL() + "/settings/backup"
	case d.subject.project != nil:
		d.url = d.page(AppURL())
	default:
		d.url = b.base
	}
	return d
}

func (d databaseBackup) webhook(success bool, message, event string) *apiwrite.Map {
	return apiwrite.M("success", success, "message", message, "event", event, "database_name", d.name, "database_uuid", d.id(),
		"database_type", d.kindValue, "frequency", d.frequency, "trigger", d.trigger)
}

func (d databaseBackup) fields(n *Notification) {
	n.field("Frequency", d.frequency, true)
	n.field("Trigger", d.triggerLabel, true)
}

func (d databaseBackup) slack() string {
	return "\n\n*Frequency:* " + d.frequency + "\n\n*Trigger:* " + d.triggerLabel
}

func (d databaseBackup) email(subject, view string, pairs ...any) Mail {
	return email(subject, view, append([]any{"name", d.name, "database_name", d.kindValue, "frequency", d.frequency, "trigger", d.triggerLabel}, pairs...)...)
}

func backupFailed(b *builder) *Notification {
	d, output := b.databaseBackup(), b.text("output")
	n := &Notification{event: "backup_failure", thread: "backup_failure", about: d.subject, ability: "viewSensitive", throttled: throttleOf[models.ScheduledDatabaseBackup](d.backup.ID), minutes: reminderMinutes}
	const title = "Database backup failed"
	n.alert(DiscordError, ":cross_mark: "+title, d.about+" has FAILED.", title, d.about+" has FAILED."+d.slack()+"\n\n*Error Output:* "+output)
	n.discord.Critical = true
	d.fields(n)
	n.field("Output", output)
	n.cards(title, "error", d.about+" was FAILED<br/><br/><b>Frequency:</b> "+d.frequency+".<br/><b>Trigger:</b> "+d.triggerLabel+"<br/><b>Reason:</b> "+output,
		d.about+" was FAILED\n\nFrequency: "+d.frequency+" .\nReason: "+output)
	n.telegram = "Coolify: " + d.about + " with frequency of " + d.frequency + " was FAILED.\nTrigger: " + d.triggerLabel + "\n\nReason:\n" + output
	n.webhook = d.webhook(false, title, "backup_failed")
	n.webhook.Set("error_output", b.given("output"))
	n.webhook.Set("url", d.url)
	subject := "Coolify: [ACTION REQUIRED] Database Backup FAILED for " + d.name
	n.mail = d.email(subject, "backup-failed", "output", b.given("output"), "reminder", reminder)
	reduced := d.email(subject, "backup-failed", "reminder", reminder)
	n.reduced = &reduced
	return n
}

// given is the text of an argument, or nil when it is null.
func (b *builder) given(name string) any {
	if raw, found := b.args[name]; !found || string(raw) == "null" {
		return nil
	}
	return b.text(name)
}

func backupSuccess(b *builder) *Notification {
	d := b.databaseBackup()
	n := &Notification{event: "backup_success", thread: "backup_success", about: d.subject}
	const title = "Database backup successful"
	n.alert(DiscordSuccess, ":white_check_mark: "+title, d.about+" was successful.", title, d.about+" was successful."+d.slack())
	d.fields(n)
	n.cards(title, "success", d.about+" was successful.<br/><br/><b>Frequency:</b> "+d.frequency+".<br/><b>Trigger:</b> "+d.triggerLabel,
		d.about+" was successful.\n\nFrequency: "+d.frequency+".")
	n.telegram = "Coolify: " + d.about + " with frequency of " + d.frequency + " was successful.\nTrigger: " + d.triggerLabel
	n.webhook = d.webhook(true, title, "backup_success")
	n.webhook.Set("url", d.url)
	n.mail = d.email("Coolify: Backup successfully done for "+d.name, "backup-success")
	return n
}

func backupUploadFailed(b *builder) *Notification {
	d, failure, page := b.databaseBackup(), b.text("s3_error"), ""
	if id := d.backup.S3StorageID; id != nil {
		if s3 := first[models.S3Storage](b, "id=$1", *id); s3 != nil {
			page = b.base + "/storages/" + s3.UUID
		}
	}
	n := &Notification{event: "backup_failure", thread: "backup_failure", about: d.subject, ability: "viewSensitive", throttled: throttleOf[models.ScheduledDatabaseBackup](d.backup.ID), minutes: reminderMinutes}
	const title = "Database backup succeeded locally, storage upload failed"
	created := d.about + " was created successfully on local storage, but failed to upload to "
	slack := created + "the backup storage." + d.slack() + "\n\n*Storage Error:* " + failure
	html := created + "the backup storage.<br/><br/><b>Frequency:</b> " + d.frequency + ".<br/><b>Trigger:</b> " + d.triggerLabel + "<br/><b>Storage Error:</b> " + failure
	plain := created + "S3.\n\nFrequency: " + d.frequency + ".\nS3 Error: " + failure
	telegram := "Coolify: " + d.about + " with frequency of " + d.frequency + " succeeded locally but failed to upload to the backup storage.\nTrigger: " + d.triggerLabel + "\n\nStorage Error:\n" + failure
	if page != "" {
		slack += "\n\n*Storage:* <" + page + "|Check Configuration>"
		html += `<br/><br/><a href="` + page + `">Check Storage Configuration</a>`
		plain += "\n\nCheck S3 Configuration: " + page
		telegram += "\n\nCheck Storage Configuration: " + page
	}
	n.alert(DiscordWarning, ":warning: "+title, created+"the backup storage.", title, slack)
	d.fields(n)
	n.field("Storage Error", failure)
	if page != "" {
		n.field("Storage", "[Check Configuration]("+page+")")
	}
	n.cards("Database backup succeeded locally, S3 upload failed", "warning", html, plain)
	n.pushover.Title = title
	n.telegram = telegram
	n.webhook = d.webhook(true, "Database backup succeeded locally, S3 upload failed", "backup_success_with_s3_warning")
	n.webhook.Set("s3_error", b.given("s3_error"))
	n.webhook.Set("url", d.url)
	if page != "" {
		n.webhook.Set("s3_storage_url", page)
	}
	subject := "Coolify: Backup succeeded locally but the storage upload failed for " + d.name
	n.mail = d.email(subject, "backup-success-with-s3-warning", "s3_error", b.given("s3_error"), "s3_storage_url", page)
	reduced := d.email(subject, "backup-success-with-s3-warning")
	n.reduced = &reduced
	return n
}

// moment is a time argument as Y-m-d H:i:s in UTC, or nil.
func (b *builder) moment(name string) any {
	text := b.text(name)
	if text == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.DateTime} {
		if at, err := time.Parse(layout, text); err == nil {
			return at.UTC().Format(time.DateTime)
		}
	}
	return text
}

// resourceOf loads a morph relation of a backup or a volume.
func (b *builder) resourceOf(class string, id any) *apiwrite.Record {
	class = strings.TrimPrefix(class, `App\Models\`)
	if class == "" || id == nil {
		return nil
	}
	return b.one(kindOf(class), "id=$1", id)
}

func backupMissing(b *builder) *Notification {
	backup := arg[models.ScheduledDatabaseBackup](b, "backup")
	database := b.place(b.resourceOf(backup.DatabaseType, backup.DatabaseID))
	name := ""
	switch {
	case database != nil && database.Raw("name") != nil:
		name = database.Text("name")
	case backup.Description != nil:
		name = *backup.Description
	default:
		name = backup.UUID
	}
	days, last := backup.MissingBackupNotificationDays, b.moment("lastExecutionAt")
	text := sprint("The enabled backup schedule for %s has produced no executions in the last %s day(s).", name, apiwrite.String(days))
	n := &Notification{event: "backup_failure", thread: "backup_failure", about: database}
	const title = "Scheduled database backup missing"
	n.alert(DiscordError, ":warning: "+title, text, title, text)
	n.discord.Critical = true
	n.cards(title, "error", text, text)
	n.telegram = "Coolify: " + text
	n.webhook = apiwrite.M("database_name", name, "days", days, "last_execution_at", last, "success", false, "message", title, "event", "backup_missing", "backup_uuid", backup.UUID)
	n.mail = email("Coolify: [ACTION REQUIRED] No recent backup for "+name, "backup-missing", "database_name", name, "days", days, "last_execution_at", last)
	return n
}

type volumeBackup struct {
	about                       *subject
	resource, target, frequency string
	url                         string
	backup                      *models.ScheduledVolumeBackup
	storage                     string // "Volume name (resource)"
}

func (b *builder) volumeBackup(backup *models.ScheduledVolumeBackup) volumeBackup {
	v := volumeBackup{backup: backup, resource: "Unknown resource", target: "Volume Unknown storage"}
	if backup != nil {
		v.frequency = backup.Frequency
		if volume := b.resourceOf(backup.BackupableType, backup.BackupableID); volume != nil {
			if volume.Model.Type == "local_file_volume" {
				v.target = "Directory " + volume.Text("fs_path")
			} else {
				v.target = "Volume " + volume.Text("name")
			}
			var owner *apiwrite.Record
			if volume.Model.Type == "node_volume" {
				var workloadID any = volume.Raw("node_workload_id")
				if volume.Raw("node_stack_id") != nil {
					mounts, err := b.List("node_volume_mount", "node_workload_id", "node_volume_id=$1", volume.ID())
					check(err)
					if len(mounts) > 0 {
						workloadID = mounts[0].Raw("node_workload_id")
					}
				}
				if workloadID != nil {
					owner = b.one("node_workload", "id=$1", workloadID)
				}
			} else {
				owner = b.resourceOf(volume.Text("resource_type"), volume.Raw("resource_id"))
			}
			if v.about = b.place(owner); v.about != nil {
				if v.about.Raw("name") != nil {
					v.resource = v.about.Text("name")
				}
				if v.about.project != nil {
					v.url = strings.TrimRight(b.base, "/") + v.about.page("")
					if volume.Model.Type == "node_volume" {
						v.url += "/backups"
					}
				}
			}
		}
	} else {
		v.target = "Unknown storage"
	}
	v.storage = v.target + " (" + v.resource + ")"
	return v
}

func (v volumeBackup) throttle() *throttle {
	if v.backup == nil {
		return nil
	}
	return throttleOf[models.ScheduledVolumeBackup](v.backup.ID)
}

func (v volumeBackup) finish(n *Notification) {
	n.about = v.about
	n.buttons = links("Open resource in Coolify", v.url)
	n.pushover.Buttons, n.ntfy.Buttons, n.gotify.Buttons = n.buttons, n.buttons, n.buttons
	if v.url != "" {
		n.field("Resource", "[Link]("+v.url+")")
		n.slack.Description += "\n\n<" + v.url + "|Open resource in Coolify>"
	}
	n.webhook.Set("url", phpvalue.OrNil(v.url))
}

func volumeBackupFailed(b *builder) *Notification {
	v, output := b.volumeBackup(arg[models.ScheduledVolumeBackup](b, "backup")), b.text("output")
	n := &Notification{event: "backup_failure", thread: "backup_failure", ability: "viewSensitive", throttled: v.throttle(), minutes: reminderMinutes}
	summary := "Storage backup of " + v.storage + " has FAILED."
	const title = "Storage backup failed"
	n.alert(DiscordError, ":cross_mark: "+title, summary, title, summary+"\n\n*Frequency:* "+v.frequency+"\n\n*Error Output:* "+output)
	n.discord.Critical = true
	n.field("Frequency", v.frequency, true)
	n.field("Output", output)
	n.cards(title, "error", summary+"<br/><br/><b>Frequency:</b> "+v.frequency+".<br/><b>Reason:</b> "+output, summary+"\n\nFrequency: "+v.frequency+".\nReason: "+output)
	n.telegram = "Coolify: " + summary + "\n\nFrequency: " + v.frequency + "\n\nReason:\n" + output
	n.webhook = apiwrite.M("success", false, "message", title, "event", "volume_backup_failed", "resource_name", v.resource, "storage", v.target, "frequency", v.frequency, "error_output", output)
	v.finish(n)
	result := func(output any) Mail {
		return email("Coolify: [ACTION REQUIRED] Storage backup FAILED for "+v.resource, "volume-backup-result", "summary", summary, "frequency", v.frequency, "output", output, "url", v.url, "reminder", reminder)
	}
	n.mail = result(output)
	reduced := result(nil)
	n.reduced = &reduced
	return n
}

func volumeBackupMissing(b *builder) *Notification {
	v, last := b.volumeBackup(arg[models.ScheduledVolumeBackup](b, "backup")), b.moment("lastExecutionAt")
	days := v.backup.MissingBackupNotificationDays
	summary := sprint("The enabled storage backup schedule for %s has produced no executions in the last %s day(s).", v.storage, apiwrite.String(days))
	const title = "Scheduled storage backup missing"
	n := &Notification{event: "backup_failure", thread: "backup_failure"}
	n.alert(DiscordError, ":warning: "+title, summary, title, summary)
	n.discord.Critical = true
	n.cards(title, "error", summary, summary)
	n.telegram = "Coolify: " + summary
	n.webhook = apiwrite.M("success", false, "message", title, "event", "volume_backup_missing", "resource_name", v.resource, "storage", v.target,
		"backup_uuid", v.backup.UUID, "days", days, "last_execution_at", last)
	v.finish(n)
	n.mail = email("Coolify: [ACTION REQUIRED] No recent storage backup for "+v.resource, "volume-backup-missing", "summary", summary, "last_execution_at", last, "url", v.url)
	return n
}

func volumeBackupSuccess(b *builder) *Notification {
	v, warning, failed := b.volumeBackup(arg[models.ScheduledVolumeBackup](b, "backup")), b.text("warning"), b.flag("uploadFailed", false)
	warned := warning != "" && warning != "0"
	n := &Notification{event: "backup_success", thread: "backup_success"}
	cardTitle, cardLevel := "Storage backup successful", "success"
	if warned {
		n.event, n.thread, n.ability, n.throttled, n.minutes = "backup_failure", "backup_failure", "viewSensitive", v.throttle(), reminderMinutes
		cardTitle, cardLevel = "Storage backup succeeded with a warning", "warning"
	}
	summaryOf := func(warning string) string {
		if failed {
			return phpvalue.TrimRight("Storage backup of " + v.storage + " was created on the server, but the upload to the backup storage failed. The local archive is kept. " + warning)
		}
		if warning != "" && warning != "0" {
			return "Storage backup of " + v.storage + " was successful. Warning: " + warning
		}
		return "Storage backup of " + v.storage + " was successful."
	}
	summary := summaryOf(warning)
	title, level, icon, color, subject := "Storage backup successful", "success", ":white_check_mark: ", DiscordSuccess, "Coolify: Storage backup successfully done for "
	if failed {
		title, level, icon, color, subject = "Storage backup upload failed", "error", ":cross_mark: ", DiscordError, "Coolify: Storage backup upload failed for "
	} else if phpvalue.Trim(warning) != "" {
		title, level, icon, color, subject = "Storage backup succeeded with a warning", "warning", ":warning: ", DiscordWarning, "Coolify: Storage backup succeeded with a warning for "
	}
	n.alert(color, icon+title, summary, title, summary+"\n\n*Frequency:* "+v.frequency)
	n.field("Frequency", v.frequency, true)
	n.cards(cardTitle, cardLevel, summary+"<br/><br/><b>Frequency:</b> "+v.frequency+".", summary+"\n\nFrequency: "+v.frequency+".")
	n.pushover.Title, n.pushover.Level = title, level
	n.telegram = "Coolify: " + summary + "\n\nFrequency: " + v.frequency
	n.webhook = apiwrite.M("success", true, "message", title, "event", "volume_backup_success", "resource_name", v.resource, "storage", v.target,
		"frequency", v.frequency, "warning", b.given("warning"), "upload_failed", failed)
	v.finish(n)
	result := func(summary string) Mail {
		return email(subject+v.resource, "volume-backup-result", "summary", summary, "frequency", v.frequency, "url", v.url)
	}
	n.mail = result(summary)
	reduced := result(summaryOf(""))
	n.reduced = &reduced
	return n
}

func volumeRecoveryFailed(b *builder) *Notification {
	execution := arg[models.ScheduledVolumeBackupExecution](b, "execution")
	v := b.volumeBackup(first[models.ScheduledVolumeBackup](b, "id=$1", execution.ScheduledVolumeBackupID))
	reason := map[string]string{
		"s3_auth": "S3 credentials were rejected", "s3_bucket": "S3 bucket is missing", "remote_command": "A command on the server failed",
	}[phpvalue.OrEmpty(execution.RecoveryError)]
	if reason == "" {
		reason = "Unknown error"
	}
	stopped := execution.StopRecoveryPending
	summary := "Recovery after the storage backup of " + v.storage + " failed: " + reason + "."
	if stopped {
		summary += " The containers stopped for the backup are still stopped, and new backups of this storage are skipped until you retry the recovery."
	} else {
		summary += " The partial S3 upload was not removed. Retry the recovery after fixing the S3 storage."
	}
	const title = "Storage backup recovery failed"
	n := &Notification{event: "backup_failure", thread: "backup_failure"}
	n.alert(DiscordError, ":cross_mark: "+title, summary, "Coolify: [ACTION REQUIRED] "+title, summary)
	n.discord.Critical = stopped
	n.cards(title, "error", "[ACTION REQUIRED] "+summary, "[ACTION REQUIRED] "+summary)
	n.telegram = "Coolify: [ACTION REQUIRED] " + summary
	n.webhook = apiwrite.M("success", false, "message", title, "event", "volume_backup_recovery_failed", "resource_name", v.resource, "storage", v.target,
		"execution_uuid", execution.UUID, "reason", execution.RecoveryError, "containers_stopped", stopped)
	v.finish(n)
	n.mail = email("Coolify: [ACTION REQUIRED] Storage backup recovery FAILED for "+v.resource, "volume-backup-recovery-failed", "summary", summary, "url", v.url)
	return n
}
