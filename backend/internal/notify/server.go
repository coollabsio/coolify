package notify

import (
	"encoding/json"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/models"
)

func init() {
	class(`Server\AutomaticSecurityUpdatesFinished`, securityUpdates)
	class(`Server\CloudServerDeletionFailed`, cloudServerDeletionFailed)
	class(`Server\DockerCleanupFailed`, cleanupFailed)
	class(`Server\DockerCleanupSuccess`, cleanupSuccess)
	class(`Server\ForceDisabled`, forceDisabled)
	class(`Server\ForceEnabled`, forceEnabled)
	class(`Server\HetznerDeletionFailed`, hetznerDeletionFailed)
	class(`Server\HighDiskUsage`, highDiskUsage)
	class(`Server\HostKeyChanged`, hostKeyChanged)
	class(`Server\Reachable`, reachable)
	class(`Server\ServerPatchCheck`, patchCheck)
	class(`Server\TraefikVersionOutdated`, traefikOutdated)
	class(`Server\Unreachable`, unreachable)
}

// automaticManagers are the package managers with automatic security updates.
var automaticManagers = []string{"apt", "dnf"}

type server struct {
	*subject
	name, url string
}

func (b *builder) server() server {
	s := server{subject: b.subject("server")}
	s.name, s.url = s.Text("name"), b.base+"/server/"+s.UUID()
	return s
}

// webhook starts the payload of a server event. The caller sets the URL last.
func (s server) webhook(success bool, message, event string, pairs ...any) *apiwrite.Map {
	return apiwrite.M(append([]any{"success", success, "message", message, "event", event, "server_name", s.name, "server_uuid", s.UUID()}, pairs...)...)
}

// data reads an argument that is an array in PHP.
func (b *builder) data(name string) *apiwrite.Map {
	return decodeMap(b.args[name])
}

func decodeMap(raw json.RawMessage) *apiwrite.Map {
	if len(raw) > 0 {
		value, err := apiwrite.Decode(raw)
		check(err)
		if m, ok := value.(*apiwrite.Map); ok && m != nil {
			return m
		}
	}
	return apiwrite.M()
}

func texts(value any) (list []string) {
	for _, item := range phpvalue.Items(value) {
		list = append(list, apiwrite.String(item))
	}
	return list
}

func securityUpdates(b *builder) *Notification {
	s, run := b.server(), b.data("run")
	url := s.url + "/security/patches"
	failed, reboot := apiwrite.Bool(run.Get("failed")), run.Get("reboot_required") == true
	packages, failures, started := texts(run.Get("packages")), texts(run.Get("errors")), apiwrite.String(run.Get("started_at"))
	short, title, level, color, icon := "Automatic security updates installed", "Automatic security updates installed on "+s.name, "success", DiscordSuccess, ":white_check_mark:"
	if reboot {
		title, level, color = "[ACTION REQUIRED] "+title+", reboot required", "warning", DiscordWarning
	}
	if failed {
		short, level, color, icon = "Automatic security updates failed", "error", DiscordError, ":cross_mark:"
		title = "[ACTION REQUIRED] Automatic security updates failed on " + s.name
	}
	lines := []string{"Run started at " + started + " (server time)."}
	if len(packages) > 0 {
		label, shown, more := "Updated packages", packages[:min(20, len(packages))], ""
		if failed {
			label = "Packages to update"
		}
		if rest := len(packages) - len(shown); rest > 0 {
			more = sprint(" and %d more", rest)
		}
		lines = append(lines, sprint("%s (%d): %s%s", label, len(packages), strings.Join(shown, ", "), more))
	}
	firstFailures := failures[:min(5, len(failures))]
	if failed && len(failures) > 0 {
		lines = append(lines, "Errors:")
		for _, failure := range firstFailures {
			lines = append(lines, "- "+phpvalue.Shorten(failure, 300))
		}
	}
	if reboot {
		lines = append(lines, "The server needs a reboot to apply the updates.")
	}
	details := strings.Join(lines, "\n")
	n := &Notification{event: "server_auto_update", thread: "server_auto_update"}
	n.alert(color, icon+" Coolify: "+title, details+"\n\n[Manage Server]("+url+")", "Coolify: "+title, details+"\n\n<"+url+"|Manage Server>")
	n.cards(short, level, title+"\n\n"+details, title+"\n\n"+details, link("Manage Server", url))
	n.telegram = "Coolify: " + title + "\n\n" + details
	n.webhook = s.webhook(!failed, short, "server_auto_security_updates", "started_at", started, "packages", run.Get("packages"), "errors", run.Get("errors"),
		"reboot_required", run.Get("reboot_required"), "url", url)
	n.mail = email("Coolify: "+title, "server-auto-security-updates", "name", s.name, "failed", failed, "started_at", started, "packages", packages,
		"error_lines", firstFailures, "reboot_required", reboot, "server_url", url)
	return n
}

func cleanupFailed(b *builder) *Notification {
	s, message := b.server(), b.text("message")
	n := &Notification{event: "docker_cleanup_failure", thread: "docker_cleanup_failure", about: s.subject, throttled: s.throttle(), minutes: reminderMinutes}
	title, text := "Docker cleanup job failed", "Docker cleanup job failed on "+s.name
	n.alert(DiscordError, ":cross_mark: Coolify: [ACTION REQUIRED] "+text, message, "Coolify: [ACTION REQUIRED] "+title, title+" on '"+s.name+"'!\n\n"+message)
	plain := "[ACTION REQUIRED] " + text + "!\n\n" + message
	n.cards(title, "error", plain, plain)
	n.telegram = "Coolify: " + plain
	n.webhook = s.webhook(false, title, "docker_cleanup_failed", "error_message", message, "url", s.url)
	n.mail = email("Coolify: [ACTION REQUIRED] "+text, "docker-cleanup-failed", "name", s.name, "text", message, "reminder", reminder)
	return n
}

func cleanupSuccess(b *builder) *Notification {
	s, message := b.server(), b.text("message")
	n := &Notification{event: "docker_cleanup_success", thread: "docker_cleanup_success", about: s.subject}
	title, text := "Docker cleanup job succeeded", "Docker cleanup job succeeded on "+s.name
	n.alert(DiscordSuccess, ":white_check_mark: Coolify: "+text, message, "Coolify: "+title, title+" on '"+s.name+"'!\n\n"+message)
	plain := text + "!\n\n" + message
	n.cards(title, "success", plain, plain)
	n.telegram = "Coolify: " + plain
	n.webhook = s.webhook(true, title, "docker_cleanup_success", "cleanup_message", message, "url", s.url)
	n.mail = email("Coolify: "+text, "docker-cleanup-success", "name", s.name, "text", message)
	return n
}

func forceDisabled(b *builder) *Notification {
	s := b.server()
	const page, stopped, update = "https://app.coolify.io/subscription", "All automations and integrations are stopped.", "Please update your subscription to enable the server again"
	text := "Server (" + s.name + ") disabled because it is not paid!"
	n := &Notification{event: "server_force_disabled", about: s.subject}
	n.alert(DiscordError, ":cross_mark: Server disabled", text, "Server disabled", text+"\n"+stopped+"\n\n"+update+": "+page)
	n.field(update+"!", "[Link]("+page+")")
	n.cards("Server disabled", "error", text+"\n "+stopped+"<br/>"+update+" [here]("+page+").", text+"\n"+stopped+"\n"+update+": "+page)
	n.telegram = "Coolify: " + text + "\n " + stopped + "\n" + update + " [here](" + page + ")."
	n.webhook = s.webhook(false, text+" "+stopped, "server_force_disabled", "url", s.url)
	n.mail = email("Coolify: "+text, "server-force-disabled", "name", s.name)
	return n
}

func forceEnabled(b *builder) *Notification {
	s := b.server()
	text, quoted := "Server ("+s.name+") enabled again!", "Server '"+s.name+"' enabled again!"
	n := &Notification{event: "server_force_enabled", about: s.subject}
	n.alert(DiscordSuccess, ":white_check_mark: Server enabled", quoted, "Server enabled", quoted)
	n.cards("Server enabled", "success", text, text)
	n.telegram = "Coolify: " + text
	n.webhook = s.webhook(true, text, "server_force_enabled", "url", s.url)
	n.mail = email("Coolify: "+text, "server-force-enabled", "name", s.name)
	return n
}

func hetznerDeletionFailed(b *builder) *Notification {
	id, failure := b.text("hetznerServerId"), b.text("errorMessage")
	n := &Notification{event: "hetzner_deletion_failure", about: &subject{Record: b.notified}}
	what := "Failed to delete Hetzner server #" + id
	const (
		removed = "The server has been removed from Coolify, but may still exist in your Hetzner Cloud account."
		advice  = removed + " Please check your Hetzner Cloud console and manually delete the server if needed."
	)
	n.alert(DiscordError, ":cross_mark: Coolify: [ACTION REQUIRED] Failed to delete Hetzner server", what+" from Hetzner Cloud.\n\n**Error:** "+failure+"\n\n"+advice,
		"Coolify: [ACTION REQUIRED] Hetzner Server Deletion Failed", what+" from Hetzner Cloud.\n\nError: "+failure+"\n\n"+advice)
	short := "[ACTION REQUIRED] " + what + ".\n\nError: " + failure + "\n\n" + removed + " Please check and manually delete if needed."
	n.cards("Hetzner Server Deletion Failed", "error", short, short)
	n.telegram = "Coolify: [ACTION REQUIRED] " + what + " from Hetzner Cloud.\n\nError: " + failure + "\n\n" + advice
	n.webhook = apiwrite.M("success", false, "message", "[ACTION REQUIRED] "+what+" from Hetzner Cloud. "+removed, "event", "hetzner_deletion_failed",
		"hetzner_server_id", apiwrite.Int(id), "error", failure, "url", b.base+"/servers")
	n.mail = email("Coolify: [ACTION REQUIRED] "+what, "hetzner-deletion-failed", "hetznerServerId", id, "errorMessage", failure)
	return n
}

func cloudServerDeletionFailed(b *builder) *Notification {
	provider, id, failure := b.text("provider"), b.text("cloudServerId"), b.text("errorMessage")
	n := &Notification{event: "hetzner_deletion_failure", about: &subject{Record: b.notified}}
	const (
		required = "[ACTION REQUIRED] "
		advice   = "The server is no longer in Coolify, but can still exist and cost money. Please check your account at the provider and delete the server there if needed."
	)
	title, summary := provider+" Server Deletion Failed", "Failed to delete server "+id+" at "+provider+"."
	text := summary + "\n\nError: " + failure + "\n\n" + advice
	n.alert(DiscordError, ":cross_mark: Coolify: "+required+title, summary+"\n\n**Error:** "+failure+"\n\n"+advice, "Coolify: "+required+title, text)
	n.cards(title, "error", required+text, required+text)
	n.telegram = "Coolify: " + required + text
	n.webhook = apiwrite.M("success", false, "message", required+summary+" "+advice, "event", "cloud_server_deletion_failed",
		"provider", provider, "cloud_server_id", id, "error", failure, "url", b.base+"/servers")
	n.mail = email("Coolify: "+required+"Failed to delete server "+id+" at "+provider, "cloud-server-deletion-failed", "summary", summary, "errorMessage", failure, "advice", advice)
	return n
}

func highDiskUsage(b *builder) *Notification {
	s := b.server()
	usage, threshold := b.text("disk_usage"), b.text("server_disk_usage_notification_threshold")
	hours := int64(24)
	if settings := first[models.ServerSetting](b, "server_id=$1", s.ID()); settings != nil {
		hours = settings.ServerDiskUsageNotificationIntervalHours
	}
	n := &Notification{event: "server_disk_usage", thread: "server_disk_usage", about: s.subject, throttled: s.throttle(), minutes: int(max(1, hours)) * 60}
	const title, tips = "High disk usage detected", "https://coolify.io/docs/knowledge-base/server/automated-cleanup"
	const cleanup = "Please cleanup your disk to prevent data-loss."
	text := "Server '" + s.name + "' high disk usage detected!"
	n.alert(DiscordError, ":cross_mark: "+title, text, title, text+"\nDisk usage: "+usage+"%\nThreshold: "+threshold+"%\n\n"+cleanup+"\nTips for cleanup: "+tips+
		"\nChange settings:\n- Threshold: "+s.url+"#advanced\n- Notifications: "+b.base+"/notifications/slack")
	n.discord.Critical = true
	n.field("Disk usage", usage+"%", true)
	n.field("Threshold", threshold+"%", true)
	n.field("What to do?", "[Link]("+tips+")", true)
	n.field("Change Settings", "[Threshold]("+s.url+"#advanced) | [Notification]("+b.base+"/notifications/discord)")
	n.cards(title, "warning", text+"<br/><br/><b>Disk usage:</b> "+usage+"%.<br/><b>Threshold:</b> "+threshold+"%.<br/>"+cleanup,
		text+"\n\nDisk usage: "+usage+"%.\nThreshold: "+threshold+"%.\n"+cleanup, link("Change settings", s.url+"#advanced"), link("Tips for cleanup", tips))
	n.buttons = nil
	// PHP gives Pushover the buttons in another form, so the links have no text and no URL.
	n.pushover.Buttons = []Button{{}, {}}
	n.telegram = "Coolify: " + text + "\nDisk usage: " + usage + "%. Threshold: " + threshold + "%.\n" + cleanup + "\nHere are some tips: " + tips + "."
	n.webhook = s.webhook(false, title, "high_disk_usage", "disk_usage", apiwrite.Int(usage), "threshold", apiwrite.Int(threshold), "url", s.url)
	n.mail = email("Coolify: Server ("+s.name+") high disk usage detected!", "high-disk-usage", "name", s.name, "disk_usage", usage, "threshold", threshold)
	return n
}

func hostKeyChanged(b *builder) *Notification {
	s := b.server()
	url := s.url + "/security#server-host-key-section"
	text := "The SSH host key of your server '" + s.name + "' does not match the key that Coolify trusts. " +
		"This occurs when the server was reinstalled, or when another machine answers at its address. " +
		"Compare the new key with the key on the server, then trust it or reset it."
	n := &Notification{event: "server_unreachable", about: s.subject}
	n.alert(DiscordError, ":warning: SSH host key changed", text, "SSH host key changed", text+"\n\nCheck the new key: "+url)
	n.field("Check the new key", "[Link]("+url+")")
	n.cards("SSH host key changed", "error", text, text, link("Check the new key", url))
	n.telegram = "Coolify: " + text
	n.webhook = s.webhook(false, "SSH host key changed", "server_ssh_host_key_changed", "url", url)
	n.mail = email("Coolify: The SSH host key of your server ("+s.name+") changed.", "server-host-key-changed", "text", text, "url", url)
	return n
}

func reachable(b *builder) *Notification {
	s := b.server()
	const on = "All automations & integrations are turned on again!"
	n := &Notification{event: "server_reachable", thread: "server_reachable", about: s.subject, limiter: "server-reachable:" + s.Text("id")}
	n.alert(DiscordSuccess, ":white_check_mark: Server '"+s.name+"' revived", on, "Server revived", "Server '"+s.name+"' revived.\n"+on)
	text := "Server '" + s.name + "' revived. " + on
	n.cards("Server revived", "success", text, text)
	n.telegram = "Coolify: " + text
	n.webhook = s.webhook(true, "Server revived", "server_reachable", "server_type", "docker", "url", s.url)
	n.mail = email("Coolify: Server ("+s.name+") revived.", "server-revived", "name", s.name)
	return n
}

func unreachable(b *builder) *Notification {
	s := b.server()
	const revive, off = "We automatically try to revive your server and turn on all automations & integrations.", "All automations & integrations are turned off!"
	text := "Your server '" + s.name + "' is unreachable."
	n := &Notification{event: "server_unreachable", thread: "server_unreachable", about: s.subject, limiter: "server-unreachable:" + s.Text("id")}
	n.alert(DiscordError, ":cross_mark: Server unreachable", text, "Server unreachable", text+"\n"+off+"\n\n*IMPORTANT:* "+revive)
	n.field("IMPORTANT", revive)
	n.cards("Server unreachable", "error", text+"<br/>"+off+"<br/><br/><b>IMPORTANT:</b> "+revive, text+"\n"+off+"\n\nIMPORTANT: "+revive)
	n.telegram = "Coolify: " + text + " " + off + " Please check your server! IMPORTANT: " + revive
	n.webhook = s.webhook(false, "Server unreachable", "server_unreachable", "server_type", "docker", "url", s.url)
	n.mail = email("Coolify: Your server ("+s.name+") is unreachable.", "server-lost-connection", "name", s.name)
	return n
}

type packageUpdate struct{ Name, From, To, Architecture, Repository, Security string }

func patchCheck(b *builder) *Notification {
	s, data := b.server(), b.data("patchData")
	url := s.url + "/security/patches"
	n := &Notification{event: "server_patch", thread: "server_patch", about: s.subject, ability: "viewSecurity"}
	or := func(value any, fallback string) string {
		if value == nil {
			return fallback
		}
		return apiwrite.String(value)
	}
	osID, manager := or(data.Get("osId"), "unknown"), or(data.Get("package_manager"), "unknown")
	head := func(bullet string) string {
		return bullet + " OS: " + phpvalue.UCFirst(osID) + "\n" + bullet + " Package Manager: " + manager + "\n"
	}
	if failure := data.Get("error"); failure != nil {
		text := apiwrite.String(failure)
		details := func(bullet string) string { return head(bullet) + bullet + " Error: " + text + "\n\n" }
		n.alert(DiscordError, ":x: Coolify: [ERROR] Failed to check patches on "+s.name,
			"**Failed to check for updates** on server "+s.name+"\n\n**Error Details:**\n"+details("•")+"[Manage Server]("+url+")",
			"Coolify: [ERROR] Server patch check failed",
			"Failed to check patches on '"+s.name+"'!\n\n*Error Details:*\n"+head("•")+"• Error: `"+text+"`\n\n\n:link: <"+url+"|Manage Server>")
		title := "[ERROR] Failed to check patches on " + s.name + "!\n\n"
		n.cards("Server patch check failed", "error", title+"Error Details:\n"+details("•"), title+"Error Details:\n"+details("-"), link("Manage Server", url))
		n.telegram = "❌ Coolify: " + title + "📊 Error Details:\n" + details("•")
		n.webhook = s.webhook(false, "Failed to check patches", "server_patch_check_error", "os_id", osID, "package_manager", manager, "error", failure, "url", url)
		n.mail = email("Coolify: [ERROR] Failed to check patches on "+s.name, "server-patches-error", "name", s.name, "error", text, "osId", phpvalue.UCFirst(osID), "package_manager", manager, "server_url", url)
		return n
	}

	total, security := apiwrite.Int(data.Get("total_updates")), data.Get("security_updates")
	var updates, risky []packageUpdate
	named := 0 // ntfy and Gotify find critical packages by name.
	for _, item := range phpvalue.Items(data.Get("updates")) {
		p, _ := item.(*apiwrite.Map)
		if p == nil {
			continue
		}
		u := packageUpdate{
			Name: apiwrite.String(p.Get("package")), From: apiwrite.String(p.Get("current_version")), To: apiwrite.String(p.Get("new_version")),
			Architecture: or(p.Get("architecture"), "unknown"), Repository: or(p.Get("repository"), "Unknown"),
		}
		if apiwrite.Bool(p.Get("security")) {
			u.Security = " [security]"
		}
		updates = append(updates, u)
		if risk := p.Get("risk"); risk != nil && !apiwrite.Blank(risk) {
			risky = append(risky, u)
		}
		if name := strings.ToLower(u.Name); slices.ContainsFunc([]string{"docker", "kernel", "openssh", "ssl"}, func(part string) bool { return strings.Contains(name, part) }) {
			named++
		}
	}
	automatic := ""
	if settings := first[models.ServerSetting](b, "server_id=$1", s.ID()); settings != nil && settings.IsAutoSecurityUpdatesEnabled && slices.Contains(automaticManagers, manager) {
		automatic = settings.AutoSecurityUpdatesTime
	}
	isAutomatic := automatic != ""
	const others = " (server time). Other updates are not installed automatically."
	breakdown, suffix := "", ""
	if security != nil {
		breakdown = sprint("• Security Updates: %d\n• Other Updates: %d\n", apiwrite.Int(security), max(0, total-apiwrite.Int(security)))
		if isAutomatic {
			breakdown += "• Automatic security updates are configured to install security updates every day at " + automatic + others + "\n"
		}
		suffix = sprint(" (%d security)", apiwrite.Int(security))
	}
	sample := func(list []packageUpdate, most int, bullet, quote, arrow, rest string) string {
		out := ""
		for _, u := range list[:min(most, len(list))] {
			out += bullet + " " + quote + u.Name + quote + ": " + u.From + " " + arrow + " " + u.To + "\n"
		}
		if len(list) > most {
			out += sprint("%s ... and %d more %s\n", bullet, len(list)-most, rest)
		}
		return out
	}
	count := sprint("%d server patches available on ", total)
	summary := head("•") + sprint("• Total Updates: %d\n", total) + breakdown + "\n"

	discord := sprint("**%d package updates** available for server %s\n\n**Summary:**\n", total, s.name) + summary
	slack := count + "'" + s.name + "'!\n\n*Summary:*\n" + summary
	telegram := "🔧 Coolify: [ACTION REQUIRED] " + count + s.name + "!\n\n📊 Summary:\n" + summary
	pushover := "[ACTION REQUIRED] " + count + s.name + "!\n\nSummary:\n" + summary
	plain := "[ACTION REQUIRED] " + count + s.name + "!\n\nSummary:\n" + head("-") + sprint("- Total Updates: %d\n\n", total)
	if len(updates) > 0 {
		discord += "**Sample Updates:**\n" + sample(updates, 5, "•", "", "→", "packages")
		telegram += "📦 Sample Updates:\n" + sample(updates, 5, "•", "", "→", "packages")
		slack += "*Sample Updates:*\n" + sample(updates, 5, "•", "`", "→", "packages")
		pushover += "Sample Updates:\n" + sample(updates, 3, "•", "", "→", "packages")
		plain += "Sample Updates:\n" + sample(updates, 3, "-", "", "->", "packages")
		if critical := len(risky); critical > 0 {
			discord += sprint("\n **Critical packages detected** (%d packages may require restarts)", critical)
			telegram += sprint("\n⚠️ Critical packages detected: %d packages may require restarts\n", critical) + sample(risky, 3, "•", "", "→", "critical packages")
			slack += sprint("\n:warning: *Critical packages detected:* %d packages may require restarts\n", critical) + sample(risky, 3, "•", "`", "→", "critical packages")
			pushover += sprint("\nCritical packages detected: %d may require restarts", critical)
		}
		if named > 0 {
			plain += sprint("\nCritical packages detected: %d may require restarts", named)
		}
		discord += "\n [Manage Server Patches](" + url + ")"
	}
	slack += "\n:link: <" + url + "|Manage Server Patches>"
	n.alert(DiscordError, ":warning: Coolify: [ACTION REQUIRED] Server patches available on "+s.name, discord, "Coolify: [ACTION REQUIRED] Server patches available", slack)
	n.cards("Server patches available", "info", pushover, plain, link("Manage Server Patches", url))
	n.pushover.Level = "error"
	n.telegram = telegram
	list := data.Get("updates")
	if list == nil {
		list = []any{}
	}
	n.webhook = s.webhook(false, "Server patches available", "server_patch_check", "total_updates", total, "os_id", osID, "package_manager", manager, "updates", list,
		"critical_packages_count", len(risky), "security_updates", security, "automatic_security_updates", isAutomatic, "reboot_required", data.Get("reboot_required"), "url", url)
	values := []any{"name", s.name, "total_updates", int(total), "updates", updates, "critical", risky, "automatic", automatic, "others", others,
		"reboot_required", apiwrite.Bool(data.Get("reboot_required")), "osId", phpvalue.UCFirst(osID), "package_manager", manager, "server_url", url}
	if security != nil {
		values = append(values, "security_updates", apiwrite.Int(security), "other_updates", max(0, total-apiwrite.Int(security)))
	}
	n.mail = email("Coolify: [ACTION REQUIRED] "+count+s.name+suffix, "server-patches", values...)
	return n
}

type outdatedServer struct {
	Name, URL, Current, Latest, Target, NewerTarget, NewerLatest string
	Patch                                                        bool
}

func traefikOutdated(b *builder) *Notification {
	version := func(value any) string {
		text := "unknown"
		if value != nil {
			text = apiwrite.String(value)
		}
		if !strings.HasPrefix(text, "v") {
			text = "v" + text
		}
		return text
	}
	var refs []struct {
		handoff.ModelRef
		Outdated json.RawMessage `json:"outdatedInfo"`
	}
	b.read("servers", &refs)
	n := &Notification{event: "traefik_outdated", thread: "traefik_outdated", about: &subject{Record: b.notified}}
	var servers []outdatedServer
	hooks, upgrades, mailUpgrades := []any{}, false, false
	for _, ref := range refs {
		rec, info := b.ref(ref.ModelRef), decodeMap(ref.Outdated)
		kind := "patch_update"
		if value := info.Get("type"); value != nil {
			kind = apiwrite.String(value)
		}
		s := outdatedServer{Name: rec.Text("name"), URL: b.base + "/server/" + rec.UUID() + "/proxy", Current: version(info.Get("current")), Latest: version(info.Get("latest")), Patch: kind == "patch_update"}
		s.Target = s.Latest
		hook := apiwrite.M("name", s.Name, "uuid", rec.UUID(), "current_version", "unknown", "latest_version", "unknown", "update_type", kind)
		for key, field := range map[string]string{"current": "current_version", "latest": "latest_version"} {
			if value := info.Get(key); value != nil {
				hook.Set(field, value)
			}
		}
		if target := info.Get("upgrade_target"); kind == "minor_upgrade" && target != nil {
			s.Target = version(target)
			hook.Set("upgrade_target", target)
		}
		if newer := info.Get("newer_branch_target"); newer != nil {
			s.NewerTarget, s.NewerLatest = apiwrite.String(newer), version(info.Get("newer_branch_latest"))
			hook.Set("newer_branch_target", newer)
			hook.Set("newer_branch_latest", info.Get("newer_branch_latest"))
		}
		upgrades = upgrades || kind == "minor_upgrade" || s.NewerTarget != ""
		mailUpgrades = mailUpgrades || !s.Patch || s.NewerTarget != ""
		hooks, servers = append(hooks, hook), append(servers, s)
	}
	lines := func(bullet, quote, arrow, also string) string {
		out := ""
		for _, s := range servers {
			line := bullet + " " + quote + s.Name + quote + ": " + s.Current
			if !s.Patch {
				out += line + " (latest patch: " + s.Latest + ") " + arrow + " " + s.Target + " (new minor version available)\n"
				continue
			}
			out += line + " " + arrow + " " + s.Target + " (patch update available)\n"
			if s.NewerTarget != "" {
				out += sprint(also, s.NewerTarget, s.NewerLatest)
			}
		}
		return out
	}
	const (
		alsoLong  = "  ↳ Also available: %s (latest patch: %s) - new minor version\n"
		alsoShort = "  Also: %s (latest: %s) - new minor version\n"
		advice    = "It is recommended to test before switching the production version."
		changelog = "Read the Traefik changelog before upgrading"
		reason    = " to understand breaking changes and new features."
	)
	when := func(text string) string {
		if upgrades {
			return text
		}
		return ""
	}
	count := sprint("%d server(s)", len(servers))
	n.alert(DiscordWarning, ":warning: Coolify: Traefik proxy outdated",
		"**"+count+"** running outdated Traefik proxy. Update recommended for security and features.\n\n**Affected servers:**\n"+lines("•", "", "→", alsoLong)+
			"\n⚠️ "+advice+when("\n\n📖 **For minor version upgrades**: "+changelog+reason),
		"Coolify: Traefik proxy outdated",
		"Traefik proxy outdated on "+count+"!\n*Affected servers:*\n"+lines("•", "`", "→", alsoLong)+"\n:warning: "+advice+when("\n\n:book: For minor version upgrades: "+changelog+reason))
	card := func(bullet, arrow string) string {
		return "Traefik proxy outdated on " + count + "!\nAffected servers:\n" + lines(bullet, "", arrow, alsoShort) + "\n" + advice + when("\n\nFor minor version upgrades: "+changelog+".")
	}
	n.cards("Traefik proxy outdated", "warning", card("•", "→"), card("-", "->"))
	n.telegram = "⚠️ Coolify: Traefik proxy outdated on " + count + "!\n\nUpdate recommended for security and features.\n📊 Affected servers:\n" + lines("•", "", "→", alsoLong) +
		"\n⚠️ " + advice + when("\n\n📖 For minor version upgrades: "+changelog+reason)
	n.webhook = apiwrite.M("success", false, "message", "Traefik proxy outdated", "event", "traefik_version_outdated", "affected_servers_count", len(servers), "servers", hooks)
	n.mail = email("Coolify: Traefik proxy outdated on "+count, "traefik-version-outdated", "servers", servers, "count", len(servers), "upgrades", mailUpgrades)
	return n
}
