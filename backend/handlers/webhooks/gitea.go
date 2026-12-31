package webhooks

import (
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/gitevents"
	"app/internal/nodepreview"
	"app/internal/phpvalue"
	"app/models"
)

// Gitea is Webhook\Gitea::normal(): the webhook of a connected Gitea or Forgejo application.
var Gitea = handle(gitea, failed)

// GiteaManual is Webhook\Gitea::manual().
var GiteaManual = handle(giteaManual, plain)

var giteaDeploys = []string{"opened", "synchronized", "reopened"}

func gitea(d *delivery) (*apiwrite.Response, error) {
	event := phpvalue.ASCIILower(d.headerText("X-Gitea-Event", "X-Forgejo-Event"))
	if event == "ping" {
		return say("pong")
	}
	if event != "push" && event != "pull_request" {
		return refuse(200, "Event not allowed. Only push and pull_request events are allowed.")
	}
	signature := d.headerText("X-Gitea-Signature", "X-Forgejo-Signature")
	if signature == "" {
		signature = d.sha256Signature()
	}
	reason, message := "webhook_signature_missing", "Missing webhook signature."
	var source *models.GiteaApp
	if signature != "" {
		reason, message = "invalid_signature", "Invalid webhook signature."
		sources, err := models.List[models.GiteaApp](d.Ctx, "id", "webhook_secret IS NOT NULL")
		if err != nil {
			return nil, err
		}
		for _, app := range sources {
			if secret := app.WebhookSecret.Text(d.Crypt); source == nil && !apiwrite.Blank(secret) && equal(sign(d.body, secret), signature) {
				source = app
			}
		}
	}
	if source == nil {
		if err := d.WebhookFailure("gitea", reason, apiwrite.M("event", event)); err != nil {
			return nil, err
		}
		return refuse(http.StatusUnauthorized, message)
	}
	repository, err := d.payload.id("repository.id", true, maxDatabaseInteger)
	if err != nil {
		return nil, err
	}
	if event == "push" {
		return d.appPush("gitea", &gitSource{class: giteaApp, id: source.ID, htmlURL: source.HTMLURL}, repository, "repository.full_name")
	}
	base := gitevents.Text(d.payload.get("pull_request.base.ref"))
	if !apiwrite.Bool(gitevents.Text(d.payload.get("pull_request.head.ref"))) || !apiwrite.Bool(base) {
		return refuse(200, "No branch found in the request.")
	}
	pr, err := readGiteaRequest(d.payload)
	if err != nil {
		return nil, err
	}
	if err := d.startSourceAppClusterPreviews(giteaClusterPull(pr, base), source.ID, source.HTMLURL, gitevents.Text(d.payload.get("repository.full_name"))); err != nil {
		return nil, err
	}
	// Unlike GitLab, a closed pull request also needs the branch of the application.
	return d.appPullRequest(" AND git_branch=$4", []any{source.ID, giteaApp, repository, base}, pr,
		slices.Contains(giteaDeploys, pr.action), pr.action == "closed", "PR title contains [skip cd] or [skip ci].")
}

func readGiteaRequest(p payload) (r request, err error) {
	r.Provider = "gitea"
	if r.action, err = p.str("action", false); err != nil {
		return r, err
	}
	if r.ID, err = p.id("number", true, maxDatabaseInteger); err != nil {
		return r, err
	}
	if r.URL, err = p.url("pull_request.html_url", false); err != nil {
		return r, err
	}
	// Newer versions send the head commit also as "after".
	if r.Commit, err = p.commit("pull_request.head.sha"); err == nil && r.Commit == "" {
		r.Commit, err = p.commit("after")
	}
	if err != nil {
		return r, err
	}
	title, err := p.str("pull_request.title", false)
	r.skip = gitevents.SkipsDeployAny(title)
	r.source, r.target, r.webhook = giteaHead(p), p.get("pull_request.base.repo.id"), p.get("repository.id")
	r.Fork = isFork(r.source, r.target)
	return r, err
}

// giteaHead is pullRequestHeadRepository(). An AGit pull request needs only read
// access, but reports the base repository as its head. Its ref stands in for the
// repository, so it counts as a fork.
func giteaHead(p payload) any {
	repository := p.get("pull_request.head.repo.id")
	ref, isText := p.get("pull_request.head.ref").(string)
	if repository == nil || phpvalue.IsArray(repository) || !isText {
		return repository
	}
	if ref = phpvalue.Trim(ref); strings.HasPrefix(ref, "refs/pull/") {
		return ref
	}
	return repository
}

func giteaManual(d *delivery) (*apiwrite.Response, error) {
	event := phpvalue.ASCIILower(d.headerText("X-Gitea-Event", "X-Forgejo-Event"))
	signature := d.sha256Signature()
	switch event {
	case "ping":
		return say("pong")
	case "push", "pull_request":
	default:
		return say("Nothing to do. Event '" + event + "' is not supported.")
	}
	var push pushEvent
	var pr request
	var branch, base string
	var err error
	if event == "push" {
		branch = pushBranch(d.payload.get("ref"))
		err = push.read(d.payload)
	} else {
		branch, base = gitevents.Text(d.payload.get("pull_request.head.ref")), gitevents.Text(d.payload.get("pull_request.base.ref"))
		pr, err = readGiteaRequest(d.payload)
	}
	if err != nil {
		return nil, err
	}
	if !apiwrite.Bool(branch) || event == "pull_request" && !apiwrite.Bool(base) {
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
	where, args := "git_branch=$1", []any{branch}
	if event == "push" {
		if err := d.beginConfigPush(nil, []any{name}, branch, push.commit, verify); err != nil {
			return nil, err
		}
	} else if args[0] = base; pr.action == "closed" {
		where, args = "", nil
	}
	apps, err := d.applications(name, where, args...)
	if err != nil {
		return nil, err
	}
	if event == "push" {
		if err := d.startManualClusterBuilds("gitea", name, branch, push.commit, push.skip, check); err != nil {
			return nil, err
		}
	}
	var pull *nodepreview.PullRequestWebhook
	if event == "pull_request" {
		pull = giteaClusterPull(pr, base)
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
	for _, app := range apps {
		ok, err := d.checkSecret("gitea", app, apiwrite.M("repository", name, "event", event), check)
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
			reply("failed", "Server is not functional.")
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
				reply("skipped", result.Message)
			default:
				if err := d.audited("gitea", "manual", app, uuid, push.commit, "repository", name); err != nil {
					return nil, err
				}
				d.named(app, "success", "Deployment queued.")
			}
		case slices.Contains(giteaDeploys, pr.action):
			if err := d.manualPreview(t, pr, "PR title contains [skip cd] or [skip ci]. Skipping preview deployment.",
				"Preview deployment queued.", "Preview deployments disabled."); err != nil {
				return nil, err
			}
		case pr.action == "closed":
			if err := d.manualClose(app, pr.ID); err != nil {
				return nil, err
			}
		}
	}
	// A redelivery of the same signed payload is one guess.
	return d.manualReply(d.attempt(signature))
}

func signedWith(verify func(secret string) bool) func(secret string) string {
	return func(secret string) string {
		if verify(secret) {
			return ""
		}
		return "invalid_signature"
	}
}

// named replies with the UUID and the name of the application.
func (d *delivery) named(app *models.Application, status, message string) {
	d.reply("status", status, "message", message, "application_uuid", app.UUID, "application_name", app.Name)
}
