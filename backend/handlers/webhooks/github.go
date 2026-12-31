package webhooks

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/gitevents"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/nodepreview"
	"app/internal/phpvalue"
	"app/models"
)

// Github is Webhook\Github::normal(): the webhook of a connected GitHub App.
var Github = handle(github, plain)

// GithubManual is Webhook\Github::manual().
var GithubManual = handle(githubManual, plain)

// githubPull is a pull_request event of GitHub.
type githubPull struct {
	action, url, title, branch, base, before, after, commit string
	id                                                      int64
	fork                                                    bool
}

func readGithubPull(p payload) (r githubPull, err error) {
	head, err := p.commit("pull_request.head.sha")
	if err != nil {
		return r, err
	}
	if r.action, err = p.str("action", true); err != nil {
		return r, err
	}
	if r.id, err = p.id("number", true, maxDatabaseInteger); err != nil {
		return r, err
	}
	if r.url, err = p.url("pull_request.html_url", true); err != nil {
		return r, err
	}
	if r.title, err = p.str("pull_request.title", false); err != nil {
		return r, err
	}
	r.branch, r.base = gitevents.Text(p.get("pull_request.head.ref")), gitevents.Text(p.get("pull_request.base.ref"))
	if r.before, err = p.commit("before"); err != nil {
		return r, err
	}
	if r.after, err = p.commit("after"); err != nil {
		return r, err
	}
	if r.after == "" {
		r.after = head
	}
	r.commit = orHead(head)
	r.fork, err = isGithubFork(p)
	return r, err
}

// isGithubFork is isForkPullRequest(). An unknown head repository, for example a
// deleted fork, counts as a fork.
func isGithubFork(p payload) (bool, error) {
	head, err := p.id("pull_request.head.repo.id", false, maxInteger)
	if err != nil {
		return false, err
	}
	base, err := p.id("pull_request.base.repo.id", false, maxInteger)
	if err != nil {
		return false, err
	}
	if head != 0 && base != 0 {
		return head != base, nil
	}
	headName, headKnown := p.get("pull_request.head.repo.full_name").(string)
	baseName, baseKnown := p.get("pull_request.base.repo.full_name").(string)
	if p.get("pull_request.head.repo.fork") == true || !headKnown || !baseKnown {
		return true, nil
	}
	return phpvalue.ASCIILower(headName) != phpvalue.ASCIILower(baseName), nil
}

// processPull starts ProcessGithubPullRequestWebhook. source is nil for a manual webhook.
func (d *delivery) processPull(app *models.Application, source any, pr githubPull, name string) {
	d.Dispatch(handoff.Job{Class: `App\Jobs\ProcessGithubPullRequestWebhook`, Args: handoff.Args{
		"applicationId": app.ID, "githubAppId": source, "action": pr.action, "pullRequestId": pr.id, "pullRequestHtmlUrl": pr.url,
		"pullRequestTitle": d.nullableText("pull_request.title"), "beforeSha": phpvalue.OrNil(pr.before), "afterSha": phpvalue.OrNil(pr.after),
		"commitSha": pr.commit, "fullName": name, "isForkPullRequest": pr.fork,
	}})
	d.reply("application", app.Name, "status", "queued", "message", "PR webhook received, processing queued.")
}

func (d *delivery) nullableText(path string) any {
	if value, ok := d.payload.get(path).(string); ok {
		return value
	}
	return nil
}

func githubManual(d *delivery) (*apiwrite.Response, error) {
	event, signature := phpvalue.ASCIILower(d.headerText("X-GitHub-Event")), d.sha256Signature()
	switch event {
	case "ping":
		return say("pong")
	case "push", "pull_request":
	default:
		return say("Nothing to do. Event '" + event + "' is not supported.")
	}
	var push pushEvent
	var pr githubPull
	var err error
	if event == "push" {
		push.branch = pushBranch(d.payload.get("ref"))
		err = push.read(d.payload)
	} else {
		pr, err = readGithubPull(d.payload)
	}
	if err != nil {
		return nil, err
	}
	if !apiwrite.Bool(push.branch+pr.branch) || event == "pull_request" && pr.action != "closed" && !apiwrite.Bool(pr.base) {
		return say("Nothing to do. No branch found in the request.")
	}
	if event == "push" && d.payload.deletesBranch() {
		return say("Nothing to do. Branch deleted.")
	}
	name := fullName(d.payload.get("repository.full_name"))
	if name == "" {
		return say("Nothing to do. Invalid repository.")
	}
	verify := func(secret string) bool { return equal(sign(d.body, secret), signature) }
	check := signedWith(verify)
	where, args := "git_branch=$1", []any{push.branch}
	if event == "push" {
		if err := d.beginConfigPush(nil, []any{name}, push.branch, push.commit, verify); err != nil {
			return nil, err
		}
	} else if args[0] = pr.base; pr.action == "closed" {
		where, args = "", nil
	}
	apps, err := d.applications(name, where, args...)
	if err != nil {
		return nil, err
	}
	if event == "push" {
		if err := d.startManualClusterBuilds("github", name, push.branch, push.commit, push.skip, check); err != nil {
			return nil, err
		}
	}
	var pull *nodepreview.PullRequestWebhook
	if event == "pull_request" {
		pull = githubClusterPull(pr)
		if err := d.startManualClusterPreviews(pull, name, check); err != nil {
			return nil, err
		}
	}
	if len(apps) == 0 {
		if event == "push" {
			return d.clusterOnlyManualResponse(d.attempt(signature))
		}
		return d.noManualApplications(pull, pr.action, d.attempt(signature))
	}
	targets, err := d.byServer(apps)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		app := t.app
		ok, err := d.checkSecret("github", app, apiwrite.M("repository", name, "mode", "manual"), check)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		switch {
		case !t.functional:
			d.reply("application", app.Name, "status", "failed", "message", "Server is not functional.")
		case event == "push" && !t.autoDeploy:
			d.named(app, "failed", "Deployments disabled.")
		case event == "push":
			uuid, result, err := d.manualPush(app, push)
			if err != nil {
				return nil, err
			}
			switch {
			case uuid == "":
			case result.Status == deployqueue.StatusSkipped:
				d.reply("application", app.Name, "status", "skipped", "message", result.Message)
			default:
				if err := d.audited("github", "manual", app, result.UUID, push.commit, "repository", name); err != nil {
					return nil, err
				}
				d.reply("application", app.Name, "status", "success", "message", "Deployment queued.",
					"application_uuid", app.UUID, "application_name", app.Name, "deployment_uuid", phpvalue.OrNil(result.UUID))
			}
		case !t.previews && pr.action != "closed":
			d.reply("application", app.Name, "status", "failed", "message", "Preview deployments disabled.")
		default:
			d.processPull(app, nil, pr, name)
		}
	}
	return d.manualReply(d.attempt(signature))
}

func github(d *delivery) (*apiwrite.Response, error) {
	event, signature := phpvalue.ASCIILower(d.headerText("X-GitHub-Event")), d.sha256Signature()
	if event == "ping" {
		return say("pong")
	}
	appID, hasID := d.header("X-GitHub-Hook-Installation-Target-Id")
	var target any
	if hasID {
		target = appID
	}
	source, err := d.githubSource(target, d.payload.get("installation.id"), signature)
	if err != nil {
		return nil, err
	}
	refuse := func(reason string, context *apiwrite.Map) (*apiwrite.Response, error) {
		if source != nil {
			context.Set("github_app_id", source.ID)
			context.Set("github_app_name", source.Name)
		}
		context.Set("installation_target_id", target)
		// The same reply for each reason does not tell which GitHub Apps are connected.
		if err := d.WebhookFailure("github", reason, context); err != nil {
			return nil, err
		}
		return say("Invalid signature.")
	}
	if source == nil {
		return refuse("github_app_not_found", apiwrite.M("mode", "app"))
	}
	secret := source.WebhookSecret.Text(d.Crypt)
	if !apiwrite.Bool(secret) {
		return refuse("webhook_secret_missing", apiwrite.M("mode", "app"))
	}
	if !equal(sign(d.body, secret), signature) {
		return refuse("invalid_signature", apiwrite.M("mode", "app"))
	}
	if err := d.recordWebhook("github_app", source.UUID); err != nil {
		return nil, err
	}
	switch event {
	case "installation", "installation_repositories":
		if d.payload.get("action") == "new_permissions_accepted" {
			d.Dispatch(handoff.Job{Class: `App\Jobs\GithubAppPermissionJob`, Args: handoff.Args{"github_app": handoff.Model("GithubApp", source.ID)}})
		}
		return say("cool")
	case "workflow_job":
		return d.workflowJob(source)
	case "push", "pull_request":
	default:
		return say("Nothing to do. Event '" + event + "' is not supported.")
	}

	repository, err := d.payload.id("repository.id", false, maxDatabaseInteger)
	if err != nil {
		return nil, err
	}
	var push pushEvent
	var pr githubPull
	name := fullName(d.payload.get("repository.full_name"))
	if event == "push" {
		push.branch = pushBranch(d.payload.get("ref"))
		err = push.read(d.payload)
	} else if pr, err = readGithubPull(d.payload); err == nil && name == "" {
		return say("Nothing to do. Invalid repository.")
	}
	if err != nil {
		return nil, err
	}
	if repository == 0 || !apiwrite.Bool(push.branch+pr.branch) || event == "pull_request" && pr.action != "closed" && !apiwrite.Bool(pr.base) {
		return say("Nothing to do. No id or branch found.")
	}
	branch, where, args := push.branch, " AND git_branch=$4", []any{repository, source.ID, githubApp, push.branch}
	var compared func() ([]string, bool, error)
	if event == "push" {
		if d.payload.deletesBranch() {
			return say("Nothing to do. Branch deleted.")
		}
		if err := d.beginConfigPush(&gitSource{class: githubApp, id: source.ID}, []any{d.payload.get("repository.full_name")}, push.branch, push.commit, nil); err != nil {
			return nil, err
		}
		compared = d.comparedOnce(source.ID, name)
	} else {
		branch, args[3] = pr.base, pr.base
		if !pr.fork && slices.Contains([]string{"opened", "synchronize", "reopened"}, pr.action) && apiwrite.Bool(pr.base) {
			if err := d.commentConfigPlans(source.ID, name, pr.base, pr.id, pr.commit); err != nil {
				return nil, err
			}
		}
		if pr.action == "closed" {
			where, args = "", args[:3]
		}
	}
	var apps []*models.Application
	if !source.IsPublic {
		if apps, err = models.List[models.Application](d.Ctx, "id", "repository_project_id=$1 AND source_id=$2 AND source_type=$3"+where, args...); err != nil {
			return nil, err
		}
	}
	if event == "push" {
		if err := d.startGithubAppClusterBuilds(source, name, push.branch, push.commit, push.skip, compared); err != nil {
			return nil, err
		}
	}
	if event == "pull_request" {
		if err := d.startGithubAppClusterPreviews(githubClusterPull(pr), source, name); err != nil {
			return nil, err
		}
	}
	if len(apps) == 0 {
		if len(d.replies) > 0 {
			return d.sendReplies()
		}
		return say("Nothing to do. No applications found with branch '" + branch + "'.")
	}
	if event == "push" && slices.ContainsFunc(apps, func(app *models.Application) bool { return !apiwrite.Blank(phpvalue.OrEmpty(app.WatchPaths)) }) {
		files, known, err := compared()
		if err != nil {
			return nil, err
		} else if known {
			push.files, push.known = files, true
		}
	}
	targets, err := d.byServer(apps)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		app := t.app
		switch {
		case !t.functional:
			d.named(app, "failed", "Server is not functional.")
		case event == "push" && !t.autoDeploy:
			d.named(app, "failed", "Deployments disabled.")
		case event == "push":
			uuid, result, err := d.manualPush(app, push)
			if err != nil {
				return nil, err
			}
			if uuid == "" {
				continue
			}
			if result.Status != deployqueue.StatusSkipped && result.UUID != "" {
				if err := d.audited("github", "app", app, result.UUID, push.commit, "github_app_id", source.ID); err != nil {
					return nil, err
				}
			}
			d.reply("status", string(result.Status), "message", result.Message, "application_uuid", app.UUID, "application_name", app.Name,
				"deployment_uuid", phpvalue.OrNil(result.UUID))
		case !t.previews && pr.action != "closed":
			d.reply("application", app.Name, "status", "failed", "message", "Preview deployments disabled.")
		default:
			d.processPull(app, source.ID, pr, name)
		}
	}
	return d.sendReplies()
}

// githubSource is githubAppForWebhook(). Two sources can have the same app and
// installation, so the signature selects the source, and the installation only
// chooses among the sources that it verifies.
func (d *delivery) githubSource(appID, installation any, signature string) (*models.GithubApp, error) {
	if appID == nil {
		return nil, nil
	}
	apps, err := models.List[models.GithubApp](d.Ctx, "id", "app_id=$1", appID)
	if err != nil {
		return nil, err
	}
	signed := []*models.GithubApp{}
	for _, app := range apps {
		if secret := app.WebhookSecret.Text(d.Crypt); !apiwrite.Blank(secret) && equal(sign(d.body, secret), signature) {
			signed = append(signed, app)
		}
	}
	if len(signed) > 0 {
		apps = signed
	}
	for _, app := range apps {
		if id := app.InstallationID; gitevents.IsNumeric(installation) && id != nil && *id == apiwrite.Int(installation) {
			return app, nil
		}
	}
	if len(apps) == 0 {
		return nil, nil
	}
	return apps[0], nil
}

// comparedOnce reads the files of the compare API at most once for a webhook.
func (d *delivery) comparedOnce(source int64, name string) func() ([]string, bool, error) {
	read := false
	var files []string
	var known bool
	var err error
	return func() ([]string, bool, error) {
		if !read {
			files, known, err = d.comparedFiles(source, name)
			read = true
		}
		return files, known, err
	}
}

// comparedFiles is githubPushComparedFiles(): the net change of the push. known
// is false when GitHub does not tell it.
func (d *delivery) comparedFiles(source int64, name string) (files []string, known bool, err error) {
	before, err := d.payload.commit("before")
	if err != nil {
		return nil, false, err
	}
	after, err := d.payload.commit("after")
	if err != nil || before == "" || after == "" || name == "" || zeros.MatchString(before) {
		return nil, false, err
	}
	client, err := gitsource.ForCall(d.Call)
	if err != nil {
		return nil, false, err
	}
	app, err := client.Github(d.Ctx, source)
	if err != nil {
		return nil, false, nil
	}
	files, known = gitevents.CommitRangeFiles(d.Ctx, client, app, name, before, after)
	return files, known, nil
}
