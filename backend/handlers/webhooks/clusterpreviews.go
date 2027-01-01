package webhooks

import (
	"strconv"

	"app/internal/apiwrite"
	"app/internal/gitevents"
	"app/internal/gitsource"
	"app/internal/nodepreview"
	"app/models"
)

// clusterPull is a pull request event for the previews of cluster applications (decision 0025). It is nil for an action that neither
// deploys nor closes a preview.
func clusterPull(provider, action string, number int64, base, commit, ref, url string, fork, skip bool) *nodepreview.PullRequestWebhook {
	deploys, closes := nodepreview.PullRequestAction(provider, action)
	if !deploys && !closes {
		return nil
	}
	event := &nodepreview.PullRequestWebhook{Provider: provider, Action: action, Closes: closes, Number: number, BaseBranch: base, Ref: ref, FromFork: fork, SkipDeploy: skip}
	if commit != "" && commit != "HEAD" {
		event.CommitSHA = &commit
	}
	if url != "" {
		event.URL = &url
	}
	return event
}

func githubClusterPull(pr githubPull) *nodepreview.PullRequestWebhook {
	event := clusterPull("github", pr.action, pr.id, pr.base, pr.commit, "refs/pull/"+strconv.FormatInt(pr.id, 10)+"/head", pr.url, pr.fork, gitevents.SkipsDeployAny(pr.title))
	if event != nil && pr.before != "" {
		event.BeforeSHA = &pr.before
	}
	if event != nil && pr.after != "" {
		event.AfterSHA = &pr.after
	}
	return event
}

// clusterPull is the event of GitLab, Gitea or Forgejo. target is the text for a pull request into another repository than the one of the
// webhook, which gets no preview.
func (r request) clusterPull(base, ref, target string) *nodepreview.PullRequestWebhook {
	event := clusterPull(r.Provider, r.action, r.ID, base, r.Commit, ref+strconv.FormatInt(r.ID, 10)+"/head", r.URL, r.Fork, r.skip)
	if event != nil && !trustedPreview(r.target, r.target, r.webhook, false) {
		event.FromFork, event.Refusal = true, &target
	}
	return event
}

func gitlabClusterPull(r request, base string) *nodepreview.PullRequestWebhook {
	return r.clusterPull(base, "refs/merge-requests/", "The target project of the merge request is not the project of the webhook.")
}

func giteaClusterPull(r request, base string) *nodepreview.PullRequestWebhook {
	return r.clusterPull(base, "refs/pull/", "The base repository of the pull request is not the repository of the webhook.")
}

// clusterPull is the event of Bitbucket. It has no ref of a pull request, so a preview builds the source branch, which is not in the
// repository for a pull request from a fork.
func (e *bitbucketEvent) clusterPull() *nodepreview.PullRequestWebhook {
	action := "pullrequest:updated"
	if e.action == "close" {
		action = "pullrequest:fulfilled"
	}
	event := clusterPull("bitbucket", action, e.ID, e.branch, e.Commit, e.sourceBranch, e.URL, e.Fork, e.skip)
	refusal := ""
	switch {
	case !trustedPreview(e.target, e.target, e.webhook, false):
		event.FromFork, refusal = true, "The destination repository of the pull request is not the repository of the webhook."
	case e.Fork:
		refusal = "Bitbucket pull requests from forks cannot have previews."
	case apiwrite.Blank(e.sourceBranch):
		refusal = "The pull request has no source branch."
	}
	if refusal != "" {
		event.Refusal = &refusal
	}
	return event
}

// clusterParents are the applications of a pull request. A deployment matches its base branch, a close each branch.
func (d *delivery) clusterParents(event *nodepreview.PullRequestWebhook, name, sourceColumn string, sourceID int64, sourceURL string) ([]*models.NodeWorkload, error) {
	branch := event.BaseBranch
	if event.Closes {
		branch = ""
	} else if branch == "" {
		return nil, nil
	}
	return d.clusterWorkloads(name, branch, sourceColumn, sourceID, sourceURL)
}

func unknownFiles() ([]string, bool) { return nil, false }

// startManualClusterPreviews deploys or removes the previews of the applications whose webhook secret passes the check.
func (d *delivery) startManualClusterPreviews(event *nodepreview.PullRequestWebhook, name string, check func(secret string) string) error {
	if event == nil {
		return nil
	}
	event.Mode = "manual"
	parents, err := d.clusterParents(event, name, "", 0, "")
	if err != nil {
		return err
	}
	for _, parent := range parents {
		ok, err := d.checkSecret(event.Provider, parent, apiwrite.M("repository", name, "mode", "manual"), check)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := d.handleClusterPull(parent, *event, unknownFiles); err != nil {
			return err
		}
	}
	return nil
}

// startSourceAppClusterPreviews does it for the applications that read the repository through a GitLab or Gitea App.
func (d *delivery) startSourceAppClusterPreviews(event *nodepreview.PullRequestWebhook, sourceID int64, sourceURL, name string) error {
	if name = fullName(name); event == nil || name == "" {
		return nil
	}
	event.Mode = "app"
	parents, err := d.clusterParents(event, name, event.Provider+"_app_id", sourceID, sourceURL)
	if err != nil {
		return err
	}
	for _, parent := range parents {
		if err := d.handleClusterPull(parent, *event, unknownFiles); err != nil {
			return err
		}
	}
	return nil
}

// startGithubAppClusterPreviews does it for a GitHub App. The message of the head commit can also skip the deployment, and GitHub tells
// the changed files for the watch paths.
func (d *delivery) startGithubAppClusterPreviews(event *nodepreview.PullRequestWebhook, source *models.GithubApp, name string) error {
	if event == nil {
		return nil
	}
	event.Mode = "app"
	parents, err := d.clusterParents(event, name, "github_app_id", source.ID, source.HTMLURL)
	if err != nil || len(parents) == 0 {
		return err
	}
	changed := unknownFiles
	if !event.Closes {
		client, err := gitsource.ForCall(d.Call)
		if err != nil {
			return err
		}
		app, err := client.Github(d.Ctx, source.ID)
		if err != nil {
			return err
		}
		if err := d.Commit(); err != nil { // GitHub can be slow.
			return err
		}
		if !event.SkipDeploy && event.CommitSHA != nil {
			event.SkipDeploy = gitevents.SkipsDeployAny(gitevents.CommitMessage(d.Ctx, client, app, name, *event.CommitSHA))
		}
		read, known, files := false, false, []string(nil)
		changed = func() ([]string, bool) {
			if !read {
				read = true
				switch {
				case event.Action != "synchronize":
					files, known = gitevents.PullRequestFiles(d.Ctx, client, app, name, event.Number)
				case event.BeforeSHA != nil && event.AfterSHA != nil:
					files, known = gitevents.CommitRangeFiles(d.Ctx, client, app, name, *event.BeforeSHA, *event.AfterSHA)
				}
			}
			return files, known
		}
	}
	for _, parent := range parents {
		if err := d.handleClusterPull(parent, *event, changed); err != nil {
			return err
		}
	}
	return nil
}

// handleClusterPull works without a transaction, because a deployment locks the cluster and can ask a registry.
func (d *delivery) handleClusterPull(parent *models.NodeWorkload, event nodepreview.PullRequestWebhook, changed func() ([]string, bool)) error {
	if err := d.Commit(); err != nil {
		return err
	}
	result, err := nodepreview.HandlePullRequest(d.Ctx, d.Acting(), parent, event, changed)
	if err != nil {
		return err
	}
	reply := []any{"application_uuid", parent.UUID, "application_name", parent.Name, "pull_request_id", result.PullRequestID, "status", result.Status, "message", result.Message}
	if result.PreviewUUID != "" {
		reply = append(reply, "preview_uuid", result.PreviewUUID)
	}
	if result.BuildUUID != "" {
		reply = append(reply, "build_uuid", result.BuildUUID)
	}
	if result.DomainError != nil {
		reply = append(reply, "domain_error", *result.DomainError)
	}
	d.reply(reply...)
	return nil
}

// noManualApplications is the reply of a signed pull request webhook without an application on a server.
func (d *delivery) noManualApplications(event *nodepreview.PullRequestWebhook, action, attempt string) (*apiwrite.Response, error) {
	if event == nil {
		return say("Nothing to do. Action '" + action + "' is not supported.")
	}
	return d.clusterOnlyManualResponse(attempt)
}
