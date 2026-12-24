package hooks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/deployqueue"
	"app/internal/gitsource"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/internal/webhooks"
)

func init() {
	live.Register("ProcessGithubPullRequestWebhook", processPullRequest, live.Options{
		Tries: 3, Timeout: time.Minute, Backoff: []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute},
	})
}

const (
	reasonMarker = "Skipped the preview deployment: the pull request title or the head commit message contains a skip marker ([skip ci] or [skip cd])."
	reasonFork   = "Skipped the preview deployment: the pull request comes from a fork and public PR deployments are disabled."
	reasonPaths  = "Skipped the preview deployment: no changed file matches the watch paths."

	listedFiles = 50
)

type pullRequest struct {
	Application int64   `json:"applicationId"`
	Source      *int64  `json:"githubAppId"`
	Action      string  `json:"action"`
	ID          int64   `json:"pullRequestId"`
	URL         string  `json:"pullRequestHtmlUrl"`
	Title       *string `json:"pullRequestTitle"`
	Before      *string `json:"beforeSha"`
	After       *string `json:"afterSha"`
	Commit      string  `json:"commitSha"`
	Repository  string  `json:"fullName"`
	Fork        bool    `json:"isForkPullRequest"`
}

func processPullRequest(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var pr pullRequest
	if err := json.Unmarshal(raw, &pr); err != nil {
		return err
	}
	switch pr.Action {
	case "closed", "close":
		return pr.close(ctx, d)
	case "opened", "synchronize", "reopened":
		err := pr.open(ctx, d)
		if errors.Is(err, composestore.ErrOldParser) {
			return live.ErrRunInPHP // The failed transaction had the first change.
		}
		return err
	}
	return nil
}

func (pr pullRequest) application(u *apiwrite.Unit) (*apiwrite.Record, error) {
	return first(u.List("application", "id", "id=$1", pr.Application))
}

func (pr pullRequest) close(ctx context.Context, d *live.Deps) error {
	var preview *apiwrite.Record
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		app, err := pr.application(u)
		if err != nil || app == nil {
			return err
		}
		preview, err = previews.Find(u, app, pr.ID)
		return err
	})
	if err != nil || preview == nil {
		return err
	}
	// The job reports no error of GitHub, so the cleanup always runs.
	updateComment(ctx, d, comment{application: pr.Application, preview: preview.ID(), status: "closed"})
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		app, err := pr.application(u)
		if err != nil || app == nil {
			return err
		}
		preview, err := previews.Find(u, app, pr.ID)
		if err != nil {
			return err
		}
		_, err = previews.Close(u, app, preview, pr.ID)
		return err
	})
}

func (pr pullRequest) open(ctx context.Context, d *live.Deps) error {
	var app, settings *apiwrite.Record
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if app, err = pr.application(u); err != nil || app == nil {
			return err
		}
		settings, err = first(u.List("application_setting", "id", "application_id=$1", app.ID()))
		return err
	})
	if err != nil || app == nil || settings == nil || !apiwrite.Bool(settings.Get("is_preview_deployments_enabled")) {
		return err
	}

	client := gitsource.ForJob(d.Write, d.HTTP, d.Remote.Cache)
	var source *gitsource.Github
	if pr.Source != nil && *pr.Source != 0 {
		if source, err = client.Github(ctx, *pr.Source); err != nil && !gitsource.ErrNotFound(err) {
			return err
		}
	}
	owner, rest, _ := strings.Cut(pr.Repository, "/")
	repo, _, _ := strings.Cut(rest, "/")
	name := owner + "/" + repo

	var title, message any
	if pr.Title != nil {
		title = *pr.Title
	}
	if source != nil && !apiwrite.Blank(owner) && !apiwrite.Blank(repo) {
		message = webhooks.CommitMessage(ctx, client, source, name, pr.Commit)
	}
	if webhooks.SkipsDeployAny(title, message) {
		return pr.skip(ctx, d, reasonMarker)
	}
	// Fork PRs carry untrusted code, so they deploy only when public previews are on.
	if pr.Fork && !apiwrite.Bool(settings.Get("is_pr_deployments_public_enabled")) {
		return pr.skip(ctx, d, reasonFork)
	}

	var files []string
	known := true
	if source != nil {
		switch {
		case pr.Action != "synchronize":
			files, known = webhooks.PullRequestFiles(ctx, client, source, name, pr.ID)
		case truthy(pr.Before) && truthy(pr.After):
			files, known = webhooks.CommitRangeFiles(ctx, client, source, name, *pr.Before, *pr.After)
		}
	}

	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		app, err := pr.application(u)
		if err != nil || app == nil {
			return err
		}
		if !apiwrite.Blank(app.Raw("watch_paths")) {
			if !known {
				log.Printf("pull request %d: GitHub gave no full list of changed files, so the watch paths are not checked", pr.ID)
			} else if matches, err := webhooks.WatchPaths(u, app, files); err != nil {
				return err
			} else if !matches {
				return pr.record(u, app, reasonPaths, watchedPaths(app.Text("watch_paths")), changedFiles(files))
			}
		}
		if _, err := previews.Open(u, app, previews.PullRequest{Provider: "github", ID: pr.ID, URL: pr.URL, Commit: pr.Commit, Fork: pr.Fork}); err != nil {
			return err
		}
		// PHP keeps the preview when the deployment is not queued.
		if err := u.Commit(); err != nil {
			return err
		}
		uuid, err := apiwrite.NewPublicID()
		if err != nil {
			return err
		}
		_, err = deployqueue.Queue(u, deployqueue.Request{Application: app, UUID: uuid, PullRequest: pr.ID, Commit: pr.Commit, Webhook: true, GitType: "github"})
		return err
	})
}

func watchedPaths(stored string) string {
	var paths []string
	for path := range strings.SplitSeq(stored, "\n") {
		if path = phpvalue.Trim(path); path != "" && path != "0" {
			paths = append(paths, path)
		}
	}
	return "Watch paths: " + strings.Join(paths, ", ")
}

func changedFiles(files []string) string {
	more := ""
	if len(files) > listedFiles {
		more = ", ..."
	}
	return fmt.Sprintf("Changed files (%d): %s%s", len(files), strings.Join(files[:min(len(files), listedFiles)], ", "), more)
}

func (pr pullRequest) skip(ctx context.Context, d *live.Deps, reason string) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		app, err := pr.application(u)
		if err != nil || app == nil {
			return err
		}
		return pr.record(u, app, reason)
	})
}

// record is recordSkippedDeployment(). The webhook already answered "queued", so
// a skip leaves a deployment with the reason.
func (pr pullRequest) record(u *apiwrite.Unit, app *apiwrite.Record, reason string, details ...string) error {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return err
	}
	var destination, server *int64
	var serverName, project, environment sql.NullString
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT COALESCE(d.id,w.id),s.id,s.name,p.uuid,e.uuid FROM applications a
 LEFT JOIN standalone_dockers d ON d.id=a.destination_id AND a.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=a.destination_id AND a.destination_type='App\Models\SwarmDocker'
 LEFT JOIN servers s ON s.id=COALESCE(d.server_id,w.server_id) AND s.deleted_at IS NULL
 LEFT JOIN environments e ON e.id=a.environment_id LEFT JOIN projects p ON p.id=e.project_id WHERE a.id=$1`, app.ID()).
		Scan(&destination, &server, &serverName, &project, &environment)
	if err != nil {
		return err
	}
	path := "/deployment/" + uuid
	if project.String != "" {
		path = "/project/" + project.String + "/environment/" + environment.String + "/application/" + app.UUID() + path
	}
	deployment, err := u.Create("application_deployment_queue", apiwrite.M(
		"application_id", app.ID(), "application_name", app.Get("name"), "deployment_uuid", uuid, "deployment_url", path,
		"server_id", number(server), "server_name", nullText(serverName), "destination_id", number(destination), "pull_request_id", pr.ID, "commit", pr.Commit,
		"commit_message", reason, "status", "skipped", "is_webhook", true, "git_type", "github", "finished_at", u.Now(),
	))
	if err != nil {
		return err
	}
	lines := deployqueue.LogOf(deployment)
	for _, line := range append([]string{reason}, details...) {
		if err := lines.Add(u, deployqueue.Entry{Text: line}); err != nil {
			return err
		}
	}
	return nil
}
