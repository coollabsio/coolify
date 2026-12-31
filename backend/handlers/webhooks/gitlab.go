package webhooks

import (
	"net/http"
	"slices"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/deployqueue"
	"app/internal/gitevents"
	"app/internal/nodepreview"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/models"
)

// Gitlab is Webhook\Gitlab::normal(): the webhook of a connected GitLab application.
var Gitlab = handle(gitlab, failed)

// GitlabManual is Webhook\Gitlab::manual().
var GitlabManual = handle(gitlabManual, func(message string) any { return []any{failed(message)} })

const gitlabEvents = "Event not allowed. Only push and merge_request events are allowed."

var (
	gitlabDeploys = []string{"open", "opened", "synchronize", "reopened", "reopen", "update"}
	gitlabCloses  = []string{"closed", "close", "merge"}
)

func refuse(status int, message string) (*apiwrite.Response, error) {
	return apiwrite.JSON(status, failed(message))
}

func gitlab(d *delivery) (*apiwrite.Response, error) {
	if d.headerText("X-Gitlab-Event") == "System Hook" {
		normalizeSystemHook(d.payload)
	}
	event := gitevents.Text(d.payload.get("object_kind"))
	if event != "push" && event != "merge_request" {
		return refuse(200, gitlabEvents)
	}
	token := d.headerText("X-Gitlab-Token")
	if !apiwrite.Bool(token) {
		if err := d.WebhookFailure("gitlab", "webhook_token_missing", apiwrite.M("event", event)); err != nil {
			return nil, err
		}
		return refuse(http.StatusUnauthorized, "Missing X-Gitlab-Token header.")
	}
	source, err := d.gitlabApp(token)
	if err != nil {
		return nil, err
	}
	if source == nil {
		if err := d.WebhookFailure("gitlab", "invalid_token", apiwrite.M("event", event)); err != nil {
			return nil, err
		}
		return refuse(http.StatusUnauthorized, "Invalid webhook token.")
	}
	if err := d.recordWebhook("gitlab_app", source.UUID); err != nil {
		return nil, err
	}
	project, err := d.payload.id("project.id", true, maxDatabaseInteger)
	if err != nil {
		return nil, err
	}
	if event == "push" {
		return d.appPush("gitlab", &gitSource{class: gitlabApp, id: source.ID, htmlURL: source.HTMLURL}, project, "project.path_with_namespace")
	}
	head, base := gitevents.Text(d.payload.get("object_attributes.source_branch")), gitevents.Text(d.payload.get("object_attributes.target_branch"))
	if !apiwrite.Bool(head) || !apiwrite.Bool(base) {
		return refuse(200, "No branch found in the request.")
	}
	mr, err := readMergeRequest(d.payload)
	if err != nil {
		return nil, err
	}
	if err := d.startSourceAppClusterPreviews(gitlabClusterPull(mr, base), source.ID, source.HTMLURL, gitevents.Text(d.payload.get("project.path_with_namespace"))); err != nil {
		return nil, err
	}
	where, args := "", []any{source.ID, gitlabApp, project}
	if !slices.Contains(gitlabCloses, mr.action) {
		where, args = " AND git_branch=$4", append(args, base)
	}
	return d.appPullRequest(where, args, mr, slices.Contains(gitlabDeploys, mr.action), slices.Contains(gitlabCloses, mr.action),
		"PR title or latest commit contains [skip cd] or [skip ci].")
}

// gitlabApp is GitlabApp::findByWebhookToken().
func (d *delivery) gitlabApp(token string) (*models.GitlabApp, error) {
	sources, err := models.List[models.GitlabApp](d.Ctx, "id", "webhook_token IS NOT NULL")
	if err != nil {
		return nil, err
	}
	for _, source := range sources {
		stored := *source.WebhookToken
		// Old rows have the token as plain text.
		if plain, err := cryptreader.String(d.Crypt, stored); err == nil {
			stored = plain
		}
		if !apiwrite.Blank(stored) && equal(stored, token) {
			return source, nil
		}
	}
	return nil, nil
}

// normalizeSystemHook is normalizeSystemHookPayload(): it gives the documented
// payload of a system hook the form of a project webhook.
func normalizeSystemHook(p payload) {
	m, _ := p.value.(*apiwrite.Map)
	if m == nil {
		return
	}
	if !m.Has("object_kind") && m.Has("event_name") {
		m.Set("object_kind", m.Get("event_name"))
	}
	project := m.Get("project")
	if !phpvalue.IsArray(project) || !m.Has("project_id") {
		return
	}
	out := apiwrite.M("id", m.Get("project_id"))
	for _, e := range gitevents.Entries(project) {
		if e.Key == "id" {
			return
		}
		out.Set(e.Key, e.Value)
	}
	m.Set("project", out)
}

// request is a pull or merge request event of GitLab, Gitea or Forgejo.
type request struct {
	previews.PullRequest
	action                  string
	skip                    bool
	source, target, webhook any // Repository ids.
}

func readMergeRequest(p payload) (r request, err error) {
	title, err := p.str("object_attributes.title", false)
	if err != nil {
		return r, err
	}
	r.Provider = "gitlab"
	if r.action, err = p.str("object_attributes.action", false); err != nil {
		return r, err
	}
	if r.ID, err = p.id("object_attributes.iid", true, maxDatabaseInteger); err != nil {
		return r, err
	}
	if r.URL, err = p.url("object_attributes.url", false); err != nil {
		return r, err
	}
	if r.Commit, err = p.commit("object_attributes.last_commit.id"); err != nil {
		return r, err
	}
	r.skip = gitevents.SkipsDeployAny(title, p.get("object_attributes.last_commit.message"))
	r.source, r.target, r.webhook = p.get("object_attributes.source_project_id"), p.get("object_attributes.target_project_id"), p.get("project.id")
	r.Fork = isFork(r.source, r.target)
	return r, nil
}

// appPush deploys the applications of a connected GitLab or Gitea source.
func (d *delivery) appPush(provider string, source *gitSource, project int64, namePath string) (*apiwrite.Response, error) {
	branch := pushBranch(d.payload.get("ref"))
	if !apiwrite.Bool(branch) {
		return refuse(200, "No branch found in the request.")
	}
	if d.payload.deletesBranch() {
		return apiwrite.JSON(200, status("skipped", "Nothing to do. Branch deleted."))
	}
	commit, err := d.payload.commit("after")
	if err != nil {
		return nil, err
	}
	if err := d.beginConfigPush(source, []any{d.payload.get(namePath)}, branch, commit, nil); err != nil {
		return nil, err
	}
	apps, err := models.List[models.Application](d.Ctx, "id", "source_id=$1 AND source_type=$2 AND repository_project_id=$3 AND git_branch=$4", source.id, source.class, project, branch)
	if err != nil {
		return nil, err
	}
	files, known := d.payload.changedFiles()
	skip := gitevents.SkipsDeploy(commitMessages(d.payload.get("commits")))
	clusterFiles, clusterKnown := clusterPushChangedFiles(provider, d.payload)
	if err := d.startSourceAppClusterBuilds(provider, source.id, source.htmlURL, gitevents.Text(d.payload.get(namePath)), branch, commit, skip, clusterFiles, clusterKnown); err != nil {
		return nil, err
	}
	for _, app := range apps {
		t, err := d.target(app)
		if err != nil {
			return nil, err
		}
		refuse := func(status, message string) {
			d.reply("application", app.Name, "status", status, "message", message)
		}
		if !t.functional {
			refuse("failed", "Server is not functional")
			continue
		}
		if !t.autoDeploy {
			refuse("failed", "Deployments disabled")
			continue
		}
		if watched, err := d.watched(app, files, known); err != nil {
			return nil, err
		} else if !watched {
			refuse("failed", "Changed files do not match watch paths.")
			continue
		}
		if skip {
			refuse("skipped", "All commits contain [skip cd] or [skip ci].")
			continue
		}
		uuid, result, err := d.deployNamed(app, orHead(commit))
		if err != nil {
			return nil, err
		}
		if err := d.audited(provider, "app", app, uuid, commit); err != nil {
			return nil, err
		}
		refuse(string(result.Status), result.Message)
	}
	return d.sendReplies()
}

// appPullRequest deploys or closes the previews of a connected GitLab or Gitea source.
func (d *delivery) appPullRequest(where string, args []any, r request, deploys, closes bool, skipped string) (*apiwrite.Response, error) {
	apps, err := models.List[models.Application](d.Ctx, "id", "source_id=$1 AND source_type=$2 AND repository_project_id=$3"+where, args...)
	if err != nil {
		return nil, err
	}
	for _, app := range apps {
		t, err := d.target(app)
		if err != nil {
			return nil, err
		}
		reply := func(status, message string) {
			d.reply("application", app.Name, "status", status, "message", message)
		}
		switch {
		case !t.functional:
			reply("failed", "Server is not functional")
		case deploys && !t.previews:
			reply("failed", "Preview deployments disabled")
		case deploys && !trustedPreview(r.source, r.target, r.webhook, t.publicPRs):
		case deploys && r.skip:
			reply("skipped", skipped)
		case deploys:
			result, err := d.deployPreview(app, r.PullRequest)
			if err != nil {
				return nil, err
			}
			reply(string(result.Status), result.Message)
		case closes:
			if found, err := d.closePreview(app, r.ID); err != nil {
				return nil, err
			} else if found {
				reply("success", "Preview deployment closed.")
			}
		}
	}
	return d.sendReplies()
}

func gitlabManual(d *delivery) (*apiwrite.Response, error) {
	event := gitevents.Text(d.payload.get("object_kind"))
	list := func(state, message string) (*apiwrite.Response, error) {
		return apiwrite.JSON(200, []any{status(state, message)})
	}
	if event != "push" && event != "merge_request" {
		return list("failed", gitlabEvents)
	}
	token := d.headerText("X-Gitlab-Token")
	// A delivery without a token does not try a secret, so it does not count as a failed attempt.
	if !apiwrite.Bool(token) {
		if err := d.WebhookFailure("gitlab", "webhook_token_missing", apiwrite.M("event", event)); err != nil {
			return nil, err
		}
		return refuseManual()
	}
	var push pushEvent
	var mr request
	var base string
	if event == "push" {
		push.branch = pushBranch(d.payload.get("ref"))
		if !apiwrite.Bool(push.branch) {
			return list("failed", "Nothing to do. No branch found in the request.")
		}
		if d.payload.deletesBranch() {
			return list("skipped", "Nothing to do. Branch deleted.")
		}
		if err := push.read(d.payload); err != nil {
			return nil, err
		}
	} else {
		base = gitevents.Text(d.payload.get("object_attributes.target_branch"))
		if !apiwrite.Bool(gitevents.Text(d.payload.get("object_attributes.source_branch"))) || !apiwrite.Bool(base) {
			return list("failed", "Nothing to do. No branch found in the request.")
		}
		var err error
		if mr, err = readMergeRequest(d.payload); err != nil {
			return nil, err
		}
	}
	name := fullName(d.payload.get("project.path_with_namespace"))
	if name == "" {
		return list("failed", "Nothing to do. Invalid repository.")
	}
	matches := func(secret string) bool { return equal(secret, token) }
	check := signedWith(matches)
	where, args := "git_branch=$1", []any{push.branch}
	if event == "push" {
		if err := d.beginConfigPush(nil, []any{name}, push.branch, push.commit, matches); err != nil {
			return nil, err
		}
	} else if args[0] = base; slices.Contains(gitlabCloses, mr.action) {
		where, args = "", nil
	}
	apps, err := d.applications(name, where, args...)
	if err != nil {
		return nil, err
	}
	if event == "push" {
		if err := d.startManualClusterBuilds("gitlab", name, push.branch, push.commit, push.skip, check); err != nil {
			return nil, err
		}
	}
	var pull *nodepreview.PullRequestWebhook
	if event == "merge_request" {
		pull = gitlabClusterPull(mr, base)
		if err := d.startManualClusterPreviews(pull, name, check); err != nil {
			return nil, err
		}
	}
	if len(apps) == 0 {
		if event == "push" {
			return d.clusterOnlyManualResponse("token:" + token)
		}
		return d.noManualApplications(pull, mr.action, "token:"+token)
	}
	for _, app := range apps {
		ok, err := d.checkSecret("gitlab", app, apiwrite.M("repository", name, "event", event), check)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		t, err := d.target(app)
		if err != nil {
			return nil, err
		}
		reply := func(status, message string) {
			d.reply("application", app.Name, "status", status, "message", message)
		}
		switch {
		case !t.functional:
			reply("failed", "Server is not functional")
		case event == "push" && !t.autoDeploy:
			d.named(app, "failed", "Deployments disabled")
		case event == "push":
			uuid, result, err := d.manualPush(app, push)
			if err != nil {
				return nil, err
			}
			switch {
			case uuid == "":
			case result.Status == deployqueue.StatusSkipped:
				d.named(app, "skipped", result.Message)
			default:
				if err := d.audited("gitlab", "manual", app, uuid, push.commit, "repository", name); err != nil {
					return nil, err
				}
				d.named(app, "success", "Deployment queued.")
			}
		case slices.Contains(gitlabDeploys, mr.action):
			if err := d.manualPreview(t, mr, "PR title or latest commit contains [skip cd] or [skip ci]. Skipping preview deployment.",
				"Preview Deployment queued", "Preview deployments disabled"); err != nil {
				return nil, err
			}
		case slices.Contains(gitlabCloses, mr.action):
			if err := d.manualClose(app, mr.ID); err != nil {
				return nil, err
			}
		default:
			reply("failed", "No action found. Contact us for debugging.")
		}
	}
	// GitLab sends a static token. A repeated wrong token is one guess.
	return d.manualReply("token:" + token)
}
