package nodepreview

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/gitevents"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodenetwork"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/models"
)

// UpdatePreviewComment is UpdateNodePreviewCommentJob::handle().
func UpdatePreviewComment(ctx context.Context, d *live.Deps, previewID, buildID int64, postedStatus *string, check int) error {
	var preview *models.NodeWorkload
	var build *models.NodeBuild
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", previewID)
		if err != nil {
			return err
		}
		if found == nil || found.DesiredState == "removed" || found.GitHubAppID == nil {
			return nil
		}
		preview = found
		latest, err := models.First[models.NodeBuild](u.Ctx, "id DESC", "node_workload_id=$1", previewID)
		if err != nil {
			return err
		}
		if latest != nil && latest.ID == buildID {
			build = latest
		}
		return nil
	})
	if err != nil || preview == nil || build == nil {
		return err
	}
	cache, err := d.Write.Cache()
	if err != nil {
		return err
	}
	client := gitsource.ForJob(d.Write, d.HTTP, cache)
	source, err := client.Github(ctx, *preview.GitHubAppID)
	if err != nil {
		if gitsource.ErrNotFound(err) {
			return nil
		}
		return err
	}
	if source.Public {
		return nil
	}
	status, final, err := commentStatus(ctx, d, preview, build)
	if err != nil {
		return err
	}
	if postedStatus == nil || *postedStatus != status {
		if err := writePreviewComment(ctx, d, client, source, preview, build, status); err != nil {
			return err
		}
	}
	if !final && check < 240 {
		next := status
		return d.Queue.Push(ctx, handoff.Job{
			Class: `App\Jobs\UpdateNodePreviewCommentJob`, Queue: "high", Delay: 15 * time.Second,
			Args: handoff.Args{"previewId": previewID, "buildId": buildID, "postedStatus": next, "check": check + 1},
		})
	}
	return nil
}

func commentStatus(ctx context.Context, d *live.Deps, preview *models.NodeWorkload, build *models.NodeBuild) (string, bool, error) {
	switch build.Status {
	case "queued":
		return "queued", false, nil
	case "running":
		return "in_progress", false, nil
	case "failed":
		return "failed", true, nil
	case "cancelled":
		return "cancelled", true, nil
	case "succeeded":
		return deployStatus(ctx, d, preview.ID, build.NodeWorkloadRevisionID)
	}
	return "queued", false, nil
}

func deployStatus(ctx context.Context, d *live.Deps, previewID int64, revisionID *int64) (string, bool, error) {
	var operation *models.NodeOperation
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if revisionID == nil {
			return nil
		}
		found, err := models.First[models.NodeOperation](u.Ctx, "id DESC",
			"node_workload_id=$1 AND node_workload_revision_id=$2 AND command_type IN ('workload.deploy.v1','workload.move.v1')",
			previewID, *revisionID)
		operation = found
		return err
	})
	if err != nil {
		return "", false, err
	}
	switch {
	case operation == nil:
		return "ready", true, nil
	case !clusternode.Final(operation.Status):
		return "in_progress", false, nil
	case operation.Status == clusternode.Succeeded:
		return "ready", true, nil
	default:
		return "failed", true, nil
	}
}

func writePreviewComment(ctx context.Context, d *live.Deps, client *gitsource.Client, source *gitsource.Github, preview *models.NodeWorkload, build *models.NodeBuild, status string) error {
	body, err := commentBody(ctx, d, preview, build, status)
	if err != nil {
		return err
	}
	repository := gitsource.Slug(text(preview.GitRepository))
	if preview.PullRequestCommentID != nil {
		endpoint := "/repos/" + repository + "/issues/comments/" + strconv.FormatInt(*preview.PullRequestCommentID, 10)
		data, _, err := client.GithubAPI(ctx, source, endpoint, http.MethodPatch, apiwrite.M("body", body), false, 0)
		if err != nil {
			return err
		}
		if message := gitevents.Text(gitevents.Get(data, "message")); message != "Not Found" {
			return nil
		}
	}
	number := int64(0)
	if preview.PullRequestID != nil {
		number = *preview.PullRequestID
	}
	endpoint := "/repos/" + repository + "/issues/" + strconv.FormatInt(number, 10) + "/comments"
	data, _, err := client.GithubAPI(ctx, source, endpoint, http.MethodPost, apiwrite.M("body", body), true, 0)
	if err != nil {
		return err
	}
	reply, _ := data.(*apiwrite.Map)
	if reply == nil || !reply.Has("id") {
		return errors.New("GitHub gave no comment ID")
	}
	commentID := apiwrite.Int(reply.Get("id"))
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", preview.ID)
		if err != nil || current == nil {
			return err
		}
		return models.UpdateQuietly(u.Ctx, current, apiwrite.M("pull_request_comment_id", commentID))
	})
}

func commentBody(ctx context.Context, d *live.Deps, preview *models.NodeWorkload, build *models.NodeBuild, status string) (string, error) {
	var parentName, projectUUID, environmentUUID string
	var settings *models.InstanceSettings
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		name := preview.Name
		if preview.PreviewOfID != nil {
			parent, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", *preview.PreviewOfID)
			if err != nil {
				return err
			}
			if parent != nil {
				name = parent.Name
			}
		}
		parentName = name
		if preview.ProjectID != nil {
			project, err := models.First[models.Project](u.Ctx, "", "id=$1", *preview.ProjectID)
			if err != nil {
				return err
			}
			if project != nil {
				projectUUID = project.UUID
			}
		}
		if preview.EnvironmentID != nil {
			environment, err := models.First[models.Environment](u.Ctx, "", "id=$1", *preview.EnvironmentID)
			if err != nil {
				return err
			}
			if environment != nil {
				environmentUUID = environment.UUID
			}
		}
		found, err := models.First[models.InstanceSettings](u.Ctx, "", "id=0")
		if err != nil {
			return err
		}
		if found == nil {
			return errors.New("Instance settings not found.")
		}
		settings = found
		return nil
	})
	if err != nil {
		return "", err
	}
	state := ""
	switch status {
	case "queued":
		state = "is queued. ⏳"
	case "in_progress":
		state = "is in progress. 🟡"
	case "ready":
		state = "is ready. 🟢"
	case "failed":
		state = "is failed. 🔴"
	case "cancelled":
		state = "was cancelled. 🚫"
	default:
		return "", errors.New("unknown preview status")
	}
	base := notify.BaseURL(settings)
	buildURL := base + commentBuildPath(projectUUID, environmentUUID, preview.UUID, build.UUID)
	logsURL := base + commentLogsPath(projectUUID, environmentUUID, preview.UUID)
	links := []string{}
	if status == "ready" {
		if routes := nodenetwork.Routes(preview); len(routes) > 0 {
			links = append(links, "[Open Preview]("+routes[0].URL()+")")
		}
	}
	links = append(links, "[Open Build Logs]("+buildURL+")", "[Open Application Logs]("+logsURL+")")
	updated := d.Now().UTC().Format("2006-01-02 15:04:05")
	return fmt.Sprintf("The preview deployment for **%s** %s\n\n%s\n\n\nLast updated at: %s UTC", parentName, state, strings.Join(links, " | "), updated), nil
}

// DeletePreviewComment is DeleteNodePreviewCommentJob::handle().
func DeletePreviewComment(ctx context.Context, d *live.Deps, githubAppID int64, repository string, commentID int64) error {
	cache, err := d.Write.Cache()
	if err != nil {
		return err
	}
	client := gitsource.ForJob(d.Write, d.HTTP, cache)
	source, err := client.Github(ctx, githubAppID)
	if err != nil {
		if gitsource.ErrNotFound(err) {
			return nil
		}
		return err
	}
	if source.Public {
		return nil
	}
	_, _, err = client.GithubAPI(ctx, source, "/repos/"+repository+"/issues/comments/"+strconv.FormatInt(commentID, 10), http.MethodDelete, nil, false, 0)
	return err
}

// RemoveClosedPreviews is RemoveClosedNodePreviewsJob::handle().
func RemoveClosedPreviews(ctx context.Context, d *live.Deps) error {
	last := int64(0)
	for {
		var batch []*models.NodeWorkload
		err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			found, err := models.Select[models.NodeWorkload](u.Ctx, `SELECT * FROM node_workloads
 WHERE preview_of_id IS NOT NULL AND (github_app_id IS NOT NULL OR gitlab_app_id IS NOT NULL OR gitea_app_id IS NOT NULL)
 AND desired_state<>'removed' AND id>$1 ORDER BY id LIMIT 100`, last)
			batch = found
			return err
		})
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		for _, preview := range batch {
			last = preview.ID
			closed, err := pullRequestIsClosed(ctx, d, preview)
			if err != nil {
				log.Printf("nodepreview: cannot read the state of the pull request of preview %s", preview.UUID)
				continue
			}
			if !closed {
				continue
			}
			if err := Remove(ctx, d.Write, preview, nil, nil); err != nil {
				log.Printf("nodepreview: cannot remove the preview %s of a closed pull request", preview.UUID)
			}
		}
		if len(batch) < 100 {
			return nil
		}
	}
}

func pullRequestIsClosed(ctx context.Context, d *live.Deps, preview *models.NodeWorkload) (bool, error) {
	cache, err := d.Write.Cache()
	if err != nil {
		return false, err
	}
	client := gitsource.ForJob(d.Write, d.HTTP, cache)
	if preview.GitHubAppID != nil {
		source, err := client.Github(ctx, *preview.GitHubAppID)
		if err != nil && !gitsource.ErrNotFound(err) {
			return false, err
		}
		if source != nil {
			number := int64(0)
			if preview.PullRequestID != nil {
				number = *preview.PullRequestID
			}
			endpoint := "/repos/" + gitsource.Slug(text(preview.GitRepository)) + "/pulls/" + strconv.FormatInt(number, 10)
			data, _, err := client.GithubAPI(ctx, source, endpoint, http.MethodGet, nil, false, 0)
			if err != nil {
				return false, err
			}
			return gitevents.Text(gitevents.Get(data, "state")) == "closed", nil
		}
	}
	if preview.GitLabAppID != nil {
		app, err := client.Gitlab(ctx, *preview.GitLabAppID)
		if err != nil && !gitsource.ErrNotFound(err) {
			return false, nil
		}
		if app != nil && app.Connected() {
			repository := sourceRepositoryPath(app.HTMLURL, text(preview.GitRepository))
			if repository == "" {
				return false, nil
			}
			number := int64(0)
			if preview.PullRequestID != nil {
				number = *preview.PullRequestID
			}
			endpoint := "/projects/" + url.QueryEscape(repository) + "/merge_requests/" + strconv.FormatInt(number, 10)
			data, err := client.OAuthAPI(ctx, app, endpoint, http.MethodGet, nil)
			if err != nil {
				return false, nil
			}
			state := gitevents.Text(gitevents.Get(data, "state"))
			return state == "closed" || state == "merged", nil
		}
	}
	if preview.GiteaAppID != nil {
		app, err := client.Gitea(ctx, *preview.GiteaAppID)
		if err != nil && !gitsource.ErrNotFound(err) {
			return false, nil
		}
		if app != nil && app.Connected() {
			repository := sourceRepositoryPath(app.HTMLURL, text(preview.GitRepository))
			if repository == "" {
				return false, nil
			}
			parts := strings.SplitN(repository, "/", 2)
			path := phpRawURL(parts[0])
			if len(parts) == 2 {
				path += "/" + phpRawURL(parts[1])
			}
			number := int64(0)
			if preview.PullRequestID != nil {
				number = *preview.PullRequestID
			}
			endpoint := "/repos/" + path + "/pulls/" + strconv.FormatInt(number, 10)
			data, err := client.OAuthAPI(ctx, app, endpoint, http.MethodGet, nil)
			if err != nil {
				return false, nil
			}
			return gitevents.Text(gitevents.Get(data, "state")) == "closed", nil
		}
	}
	return false, nil
}

func phpRawURL(value string) string { return phpvalue.RawURLEncode(value) }
