package notify

import (
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/models"
)

func init() {
	class(`Application\DeploymentFailed`, deploymentFailed)
	class(`Application\DeploymentSuccess`, deploymentSuccess)
	class(`Application\PreviewApprovalRequired`, approvalRequired)
	class(`Application\RestartLimitReached`, restartLimit)
	class(`Application\StatusChanged`, statusChanged)
	class(`Container\ContainerRestarted`, containerRestarted)
	class(`Node\ClusterDeploymentFailed`, clusterDeploymentFailed)
	class(`Node\ClusterDeploymentSuccess`, clusterDeploymentSuccess)
}

const (
	pageOfTask     = "Open task in Coolify"
	pageOfResource = "Open Resource in Coolify"
)

// commit is the component <x-emails.deployment-commit> with the details of the deployment.
func (b *builder) commit(app *apiwrite.Record, deployment *models.ApplicationDeploymentQueue, preview *models.ApplicationPreview) string {
	if deployment == nil {
		return ""
	}
	if !b.showsCommit() {
		return ""
	}
	var parts []string
	if sha := phpvalue.Trim(deployment.Commit); shaText.MatchString(sha) {
		branch := ""
		if preview == nil {
			branch = app.Text("git_branch")
		}
		parts = append(parts, commitLine(sha, b.commitURL(app, sha), branch))
	}
	if message := phpvalue.Shorten(phpvalue.Trim(strings.ToValidUTF8(phpvalue.OrEmpty(deployment.CommitMessage), "?")), 1000); message != "" && message != "0" {
		var paragraphs []string
		for _, paragraph := range paragraphBreak.Split(strings.ReplaceAll(message, "\r\n", "\n"), -1) {
			var lines []string
			for _, line := range lineBreak.Split(paragraph, -1) {
				if line = escapeMarkdown(phpvalue.Trim(line)); line != "" {
					lines = append(lines, line)
				}
			}
			if len(lines) > 0 {
				paragraphs = append(paragraphs, strings.Join(lines, "\\\n"))
			}
		}
		if len(paragraphs) > 0 {
			parts = append(parts, "**Commit message:**\n\n"+e(strings.Join(paragraphs, "\n\n")))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "\n\n") + "\n\n"
}

func (b *builder) showsCommit() bool {
	settings := first[models.EmailNotificationSettings](b, "team_id=$1", b.notified.ID())
	return settings != nil && settings.DeploymentCommitDetailsEmailNotifications
}

func commitLine(sha, url, branch string) string {
	line := "**Commit:** " + e(sha[:7])
	if url != "" {
		line = "**Commit:** [" + e(sha[:7]) + "](" + e(url) + ")"
	}
	if phpvalue.Trim(branch) != "" {
		line += " on " + e(escapeMarkdown(branch))
	}
	return line
}

var (
	shaText        = regexp.MustCompile(`(?i)^[0-9a-f]{7,64}$`)
	paragraphBreak = regexp.MustCompile(`(?:\r\n|[\n\v\f\r\x{85}\x{2028}\x{2029}])\s*(?:\r\n|[\n\v\f\r\x{85}\x{2028}\x{2029}])`)
	lineBreak      = regexp.MustCompile(`\r\n|[\n\v\f\r\x{85}\x{2028}\x{2029}]`)
)

// commitURL is Application::gitCommitLink().
func (b *builder) commitURL(app *apiwrite.Record, sha string) string {
	typed, err := models.Of[models.Application](app)
	check(err)
	return gitsource.CommitURL(typed, b.source(app), sha)
}

func (b *builder) source(app *apiwrite.Record) *apiwrite.Record {
	for _, kind := range []string{"github_app", "gitlab_app", "gitea_app"} {
		if app.Raw("source_id") != nil && app.Text("source_type") == apiwrite.ModelOf(kind).Class {
			return b.one(kind, "id=$1", app.Raw("source_id"))
		}
	}
	return nil
}

// publicURL is the first of Application::publicUrls().
func (b *builder) publicURL(app *apiwrite.Record) string {
	if app.Text("build_pack") != "dockercompose" && !apiwrite.Blank(app.Raw("custom_labels")) {
		if settings := first[models.ApplicationSetting](b, "application_id=$1", app.ID()); settings != nil && !settings.IsContainerLabelReadonlyEnabled {
			if urls := dns.LabelURLs(app.Text("custom_labels")); len(urls) > 0 {
				return urls[0]
			}
		}
	}
	for url := range strings.SplitSeq(app.Text("fqdn"), ",") {
		if url = phpvalue.Trim(url); url != "" && url != "0" {
			return url
		}
	}
	return ""
}

// deployment has the values that both results of a deployment share.
type deployment struct {
	*subject
	preview                         *models.ApplicationPreview
	uuid, name, project, place, url string
	pull                            int64
	domain                          string // The domain of the preview.
	commit                          string
}

func (b *builder) deployment() deployment {
	d := deployment{subject: b.subject("application"), preview: arg[models.ApplicationPreview](b, "preview"), uuid: b.text("deployment_uuid")}
	d.name, d.project, d.place = d.Text("name"), apiwrite.String(d.projectName()), apiwrite.String(d.environmentName())
	d.url = d.page(b.base) + "/deployment/" + d.uuid
	if d.preview != nil {
		d.pull, d.domain = d.preview.PullRequestID, phpvalue.OrEmpty(d.preview.FQDN)
	}
	d.commit = b.commit(d.Record, arg[models.ApplicationDeploymentQueue](b, "deployment"), d.preview)
	return d
}

// clusterDeployment is deployment for an application on a cluster. A failed build has the same notification as a failed deployment.
func (b *builder) clusterDeployment() (d deployment, fqdn string) {
	var ref handoff.ModelRef
	b.read("resource", &ref)
	var rec *apiwrite.Record
	var err error
	var workload *models.NodeWorkload
	if strings.HasSuffix(ref.Model, "NodeStack") {
		rec, err = models.Record(b.Ctx, arg[models.NodeStack](b, "resource"))
	} else {
		workload = arg[models.NodeWorkload](b, "resource")
		rec, err = models.Record(b.Ctx, workload)
	}
	check(err)
	d = deployment{subject: b.place(rec), uuid: b.text("deployment_uuid"), url: b.text("deployment_url")}
	d.name, d.project, d.place = d.Text("name"), apiwrite.String(d.projectName()), apiwrite.String(d.environmentName())
	if sha := b.text("commitSha"); shaText.MatchString(sha) && b.showsCommit() {
		d.commit = commitLine(sha, "", d.Text("git_branch")) + "\n\n"
	}
	if workload == nil {
		return d, "" // Each service of a stack has its own domains.
	}
	return d, routeURL(workload.DomainRoutes.Decode())
}

// routeURL is the first domain of a cluster application, or empty.
func routeURL(stored any) string {
	if routes, ok := stored.([]any); ok && len(routes) > 0 {
		if route, ok := routes[0].(*apiwrite.Map); ok && route != nil {
			return apiwrite.String(route.Get("scheme")) + "://" + apiwrite.String(route.Get("host")) + apiwrite.String(route.Get("path"))
		}
	}
	return ""
}

func (d deployment) fields(n *Notification, logs string) {
	n.field("Project", d.project, true)
	n.field("Environment", d.place, true)
	n.field("Name", d.name, true)
	n.field(logs, "[Link]("+d.url+")")
}

func (d deployment) slack() string {
	return "\n\n*Project:* " + d.project + "\n*Environment:* " + d.place + "\n*<" + d.url + "|Deployment Logs>*"
}

func (d deployment) webhook(success bool, message, event, fqdn string) *apiwrite.Map {
	data := apiwrite.M("success", success, "message", message, "event", event, "application_name", d.name, "application_uuid", d.id(),
		"deployment_uuid", d.uuid, "deployment_url", d.url, "project", d.projectName(), "environment", d.place)
	if d.preview != nil {
		data.Set("pull_request_id", d.pull)
		data.Set("preview_fqdn", d.preview.FQDN)
	}
	if fqdn != "" {
		data.Set("fqdn", fqdn)
	}
	return data
}

// blocked returns the title of a deployment that the image scan stopped, for email and for chat.
func (b *builder) blocked(d deployment) (mail, chat string) {
	deployment := first[models.ApplicationDeploymentQueue](b, "deployment_uuid=$1", d.uuid)
	if deployment == nil {
		return "", ""
	}
	gate, _ := deployment.ScanGateResult.Decode().(*apiwrite.Map)
	if gate == nil || !apiwrite.Bool(gate.Get("blocked")) {
		return "", ""
	}
	headline := func(text string) string {
		text = strings.TrimRight(plainText(clip(text, 300)), ".")
		switch {
		case text == "":
			return "Deploy blocked by the image scan"
		case strings.HasPrefix(text, "Deploy blocked"):
			return text
		}
		return "Deploy blocked: " + text
	}
	counted := apiwrite.String(gate.Get("headline"))
	mail = headline(counted)
	switch plain := gate.Get("headline_plain"); {
	case plain != nil:
		chat = headline(apiwrite.String(plain))
	case strings.ContainsAny(counted, "0123456789"):
		chat = headline("") // It may count the problems.
	default:
		chat = mail
	}
	return mail, chat
}

func deploymentFailed(b *builder) *Notification {
	d := b.deployment()
	mailTitle, blocked := b.blocked(d)
	return d.failed(firstDomain(d.Text("fqdn")), mailTitle, blocked)
}

func clusterDeploymentFailed(b *builder) *Notification {
	d, fqdn := b.clusterDeployment()
	return d.failed(fqdn, "", "")
}

// failed gets the titles of blocked().
func (d deployment) failed(fqdn, mailTitle, blocked string) *Notification {
	n := &Notification{event: "deployment_failure", thread: "deployment_failure", about: d.subject}

	title, text, slack := "Deployment failed", "Deployment failed for "+d.name, ""
	telegram := "Coolify: Deployment failed of " + d.name + " (" + fqdn + "): "
	discord := ""
	if fqdn != "" {
		discord, slack = "[Open application]("+fqdn+")", "\nApplication URL: "+fqdn
	}
	if d.preview != nil {
		title, text, slack = sprint("Pull request #%d deployment failed", d.pull), "Pull request deployment failed for "+d.name, ""
		telegram = sprint("Coolify: Pull request #%d of %s (%s) deployment failed: ", d.pull, d.name, d.domain)
		discord = sprint("Pull request: %d", d.pull)
		if d.domain != "" {
			slack = "\nPreview URL: " + d.domain
		}
	}
	slackTitle, slack := title, text+slack
	discordTitle := ":cross_mark: Deployment failed"
	n.cards(title, "error", text, text, link("Deployment logs", d.url))
	if blocked != "" {
		discordTitle, slackTitle, slack = blocked, blocked, "The image scan blocked the deployment of "+slackEscape(d.name)+"."
		telegram = "Coolify: " + blocked + " (" + d.name + "): "
		n.pushover.Title, n.pushover.Message = blocked, "The image scan blocked the deployment of "+htmlEscape(d.name)+"."
	}
	n.telegram = telegram
	n.alert(DiscordError, discordTitle, discord, slackTitle, slack+d.slack())
	n.discord.Critical = true
	d.fields(n, "Deployment Logs")
	if d.preview != nil && fqdn != "" {
		n.field("Domain", fqdn, true)
	}
	message := "Deployment failed"
	if blocked != "" {
		message = blocked
	}
	n.webhook = d.webhook(false, message, "deployment_failed", fqdn)
	if blocked != "" {
		n.webhook.Set("blocked", true)
	}

	subject, address := "Coolify: Deployment failed of "+d.name+".", fqdn
	if d.pull != 0 {
		subject = sprint("Coolify: Deployment failed of pull request #%d of %s.", d.pull, d.name)
		address = d.domain
	}
	if mailTitle != "" {
		subject, address = "Coolify: "+mailTitle+" ("+d.name+").", fqdn
	}
	n.mail = email(subject, "application-deployment-failed", "commit", d.commit, "name", d.name, "fqdn", address, "deployment_url", d.url,
		"pull_request_id", int(d.pull), "blocked", markdownEscape(mailTitle))
	return n
}

func deploymentSuccess(b *builder) *Notification {
	d := b.deployment()
	return d.succeeded(b.publicURL(d.Record))
}

func clusterDeploymentSuccess(b *builder) *Notification {
	d, fqdn := b.clusterDeployment()
	return d.succeeded(fqdn)
}

func (d deployment) succeeded(fqdn string) *Notification {
	n := &Notification{event: "deployment_success", thread: "deployment_success", about: d.subject}

	title, text, slack := "New version successfully deployed", "New version successfully deployed of "+d.name, ""
	telegram, address, discordTitle, discord := "✅ "+text, fqdn, ":white_check_mark: New version successfully deployed", ""
	if fqdn != "" {
		discord, slack = "[Open application]("+fqdn+")", "\nApplication URL: "+fqdn
	}
	if d.preview != nil {
		title, text, slack = sprint("Pull request #%d successfully deployed", d.pull), sprint("New PR%d version successfully deployed of %s", d.pull, d.name), ""
		telegram, address, discordTitle, discord = "Coolify: "+text, d.domain, ":white_check_mark: Preview deployment successful", sprint("Pull request: %d", d.pull)
		if d.domain != "" {
			slack = "\nPreview URL: " + d.domain
		}
	}
	n.alert(DiscordSuccess, discordTitle, discord, title, "New version successfully deployed for "+d.name+slack+d.slack())
	if d.preview != nil && d.domain != "" {
		n.field("Application", "[Link]("+d.domain+")")
	}
	d.fields(n, "Deployment logs")
	n.cards(title, "success", text, text, append(links("Open Application", address), link("Deployment logs", d.url))...)
	n.telegram = telegram
	n.webhook = d.webhook(true, "New version successfully deployed", "deployment_success", fqdn)

	subject := "Coolify: New version is deployed of " + d.name
	if d.pull != 0 {
		subject = sprint("Coolify: Pull request #%d of %s deployed successfully", d.pull, d.name)
	} else {
		address = fqdn
	}
	n.mail = email(subject, "application-deployment-success", "commit", d.commit, "name", d.name, "fqdn", address, "deployment_url", d.url, "pull_request_id", int(d.pull))
	return n
}

func approvalRequired(b *builder) *Notification {
	app, preview := b.subject("application"), arg[models.ApplicationPreview](b, "preview")
	name, commit, pull := app.Text("name"), phpvalue.OrEmpty(preview.PendingApprovalCommit), preview.PullRequestID
	page := app.page(b.base)
	approve, project, place := page+"/preview-deployments", apiwrite.String(app.projectName()), apiwrite.String(app.environmentName())
	// Only a job that waited in Horizon knows the commit that it was queued for.
	replaced := b.text("commit") != "" && b.text("commit") != commit
	n := &Notification{event: "deployment_failure", stale: phpvalue.Trim(commit) == "" || replaced}
	title := sprint("Pull request #%d waits for approval", pull)
	n.alert(DiscordWarning, ":raised_hand: Preview waits for approval", sprint("Pull request #%d comes from a fork. An admin must approve commit %s.", pull, commit),
		title, sprint("Pull request #%d of %s comes from a fork. An admin must approve commit %s.\n\n*Project:* %s\n*Environment:* %s\n*<%s|Approve>*", pull, name, commit, project, place, approve))
	n.field("Project", project, true)
	n.field("Environment", place, true)
	n.field("Name", name, true)
	n.field("Approve", "[Link]("+approve+")")
	text := sprint("A fork pull request of %s waits for an admin approval of commit %s.", name, commit)
	n.cards(title, "warning", text, text, link("Approve", approve))
	n.telegram = sprint("Coolify: Pull request #%d of %s comes from a fork. Commit %s waits for an admin approval.", pull, name, commit)
	n.webhook = apiwrite.M("success", false, "message", "Preview deployment waits for approval", "event", "preview_approval_required",
		"application_name", name, "application_uuid", app.id(), "pull_request_id", pull, "pull_request_url", preview.PullRequestHTMLURL, "commit", commit,
		"approve_url", approve, "deployment_url", page+"/deployment/"+b.text("deployment_uuid"), "project", app.projectName(), "environment", app.environmentName())
	n.mail = email(sprint("Coolify: Pull request #%d of %s waits for approval", pull, name), "application-preview-approval-required",
		"name", name, "pull_request_id", pull, "commit", commit, "pull_request_url", preview.PullRequestHTMLURL, "previews_url", approve)
	return n
}

// title is the name of the resource in its status messages.
func (s *subject) title() string {
	if s.Model.Type == "application_preview" {
		return sprint("%s PR #%d", text(s.owner, "name"), apiwrite.Int(s.Raw("pull_request_id")))
	}
	return s.Text("name")
}

// domain is the first domain of the resource, or null.
func (s *subject) domain() any {
	if fqdn, ok := s.Get("fqdn").(string); ok {
		return firstDomain(fqdn)
	}
	if s.Model.Type == "node_workload" {
		return phpvalue.OrNil(routeURL(s.Get("domain_routes")))
	}
	return nil
}

func restartLimit(b *builder) *Notification {
	s := b.subject("resource")
	name, url, count := s.title(), s.page(b.base), apiwrite.Int(s.Raw("restart_count"))
	most := s.Raw("max_restart_count")
	if s.Model.Type == "application_preview" {
		if of := value(s.owner, "max_restart_count"); of != nil {
			most = of
		}
	}
	top := apiwrite.Int(most)
	n := &Notification{event: "restart_limit_reached", thread: "restart_limit_reached", about: s}
	stopped := sprint("%s has been stopped after %d restarts (limit: %d)", name, count, top)
	n.alert(DiscordError, ":warning: Restart limit reached", stopped+".\n\n["+pageOfResource+"]("+url+")",
		"Restart limit reached", stopped+"\n\n*Project:* "+apiwrite.String(s.projectName())+"\n*Environment:* "+apiwrite.String(s.environmentName())+"\n*Resource URL:* "+url)
	n.discord.Critical = true
	n.telegram = "Coolify: " + stopped + "."
	n.cards("Restart limit reached", "error", stopped+".", stopped+".", link(pageOfResource, url))
	n.webhook = apiwrite.M("success", false, "message", "Restart limit reached", "event", "restart_limit_reached", "application_name", name, "application_uuid", s.id(),
		"resource_name", name, "resource_uuid", s.id(), "restart_count", count, "max_restart_count", top, "url", url,
		"project", nil, "environment", apiwrite.String(s.environmentName()), "fqdn", s.domain())
	if s.owner == nil {
		n.webhook.Set("project", s.projectName())
	}
	n.mail = email(sprint("Coolify: %s stopped - restart limit reached (%d/%d)", name, count, top), "application-restart-limit-reached",
		"name", name, "resource_url", url, "restart_count", count, "max_restart_count", top)
	return n
}

func statusChanged(b *builder) *Notification {
	s := b.subject("resource")
	name, url := s.title(), s.page(b.base)
	if of := s.Raw("preview_of_id"); s.Model.Type == "node_workload" && of != nil {
		name = sprint("%s PR #%d", text(b.one("node_workload", "id=$1", of), "name"), apiwrite.Int(s.Raw("pull_request_id")))
	}
	n := &Notification{event: "status_change", thread: "status_change", about: s, throttled: s.throttle(), minutes: 15}
	n.alert(DiscordError, ":cross_mark: Resource stopped", name+" has stopped.\n\n["+pageOfResource+"]("+url+")",
		"Resource stopped", name+" has stopped\n\n*Project:* "+apiwrite.String(s.projectName())+"\n*Environment:* "+apiwrite.String(s.environmentName())+"\n*Resource URL:* "+url)
	n.discord.Critical = true
	n.telegram = "Coolify: " + name + " has stopped."
	n.cards("Application stopped", "error", name+" has stopped.", name+" has been stopped.", link("Open Application in Coolify", url))
	n.buttons = []Button{link(pageOfResource, url)}
	n.pushover.Title, n.pushover.Buttons = "Resource stopped", n.buttons
	n.webhook = apiwrite.M("success", false, "message", "Resource stopped", "event", "status_changed", "status", "exited", "application_name", name, "application_uuid", s.id(),
		"resource_name", name, "resource_uuid", s.id(), "url", url, "project", s.projectName(), "environment", s.environmentName(), "fqdn", s.domain())
	n.mail = email("Coolify: "+name+" has stopped", "application-status-changes", "name", name, "resource_url", url)
	return n
}

func containerRestarted(b *builder) *Notification {
	name, server, url, resource := b.text("name"), b.subject("server"), b.text("url"), b.subject("restartedResource")
	host := server.Text("name")
	n := &Notification{event: "status_change", thread: "status_change", about: server, minutes: 60}
	if resource != nil {
		n.about, n.throttled = resource, resource.throttle()
	}
	text := sprint("A resource (%s) has been restarted automatically on %s", name, host)
	slack := text
	if url != "" {
		slack += "\n*Resource URL:* " + url
	}
	n.alert(DiscordInfo, ":warning: Resource restarted", name+" has been restarted automatically on "+host+".", "Resource restarted", slack)
	n.slack.Color = SlackWarning
	n.cards("Resource restarted", "warning", text, text, links("Check Resource in Coolify", url)...)
	n.pushover.Buttons, n.buttons = links("Check Proxy in Coolify", url), nil
	n.telegram = "Coolify: " + text
	n.webhook = apiwrite.M("success", true, "message", "Resource restarted automatically", "event", "container_restarted",
		"container_name", name, "server_name", host, "server_uuid", server.id())
	if url != "" {
		n.field("Resource", "[Link]("+url+")")
		// PHP nests the button one level too deep, so the job finds no text and no URL.
		n.buttons = []Button{{}}
		n.webhook.Set("url", url)
	}
	n.mail = email("Coolify: "+text, "container-restarted", "containerName", name, "serverName", host)
	return n
}
