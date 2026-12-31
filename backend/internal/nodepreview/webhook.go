package nodepreview

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/gitevents"
	"app/internal/gitsource"
	"app/internal/workload"
	"app/models"
)

// OlderCommit is StartNodeBuild::OLDER_COMMIT.
const OlderCommit = "This commit is older than the latest pushed commit of this application. It was not built."

// PullRequestActions are the v4 actions of each provider that deploy or close a preview.
var PullRequestActions = map[string]struct{ Deploy, Close []string }{
	"github":    {Deploy: []string{"opened", "synchronize", "reopened"}, Close: []string{"closed"}},
	"gitlab":    {Deploy: []string{"open", "opened", "synchronize", "reopened", "reopen", "update"}, Close: []string{"closed", "close", "merge"}},
	"gitea":     {Deploy: []string{"opened", "synchronized", "reopened"}, Close: []string{"closed"}},
	"bitbucket": {Deploy: []string{"pullrequest:created", "pullrequest:updated"}, Close: []string{"pullrequest:rejected", "pullrequest:fulfilled"}},
}

// PullRequestAction tells whether the action deploys or closes a preview of provider.
func PullRequestAction(provider, action string) (deploys, closes bool) {
	actions, known := PullRequestActions[provider]
	if !known {
		return false, false
	}
	for _, name := range actions.Deploy {
		if name == action {
			return true, false
		}
	}
	for _, name := range actions.Close {
		if name == action {
			return false, true
		}
	}
	return false, false
}

// PullRequestWebhook is App\Support\PullRequestWebhook.
type PullRequestWebhook struct {
	Provider   string
	Mode       string // "manual" or "app"
	Closes     bool
	Number     int64
	BaseBranch string
	CommitSHA  *string
	Ref        string
	URL        *string
	FromFork   bool
	SkipDeploy bool
	Refusal    *string
	Action     string
	BeforeSHA  *string
	AfterSHA   *string
}

// WebhookResult is one entry of a webhook reply for a cluster application.
type WebhookResult struct {
	PullRequestID int64
	Status        string
	Message       string
	PreviewUUID   string
	BuildUUID     string
	DomainError   *string
}

// HandlePullRequest is handleClusterPullRequest() of StartsClusterWebhookBuilds.
// The caller matched the parent and checked the secret or App signature.
// changedFiles returns nil, false when the provider gives no complete list.
func HandlePullRequest(ctx context.Context, s *apiwrite.Service, parent *models.NodeWorkload, event PullRequestWebhook, changedFiles func() ([]string, bool)) (WebhookResult, error) {
	result := WebhookResult{PullRequestID: event.Number}
	contextMap := func(preview *models.NodeWorkload) *apiwrite.Map {
		m := apiwrite.M("team_id", parent.TeamID, "provider", event.Provider, "mode", event.Mode, "workload_uuid", parent.UUID, "pull_request_id", event.Number)
		if preview != nil {
			m.Set("preview_uuid", preview.UUID)
		}
		return m
	}
	if event.Closes {
		var preview *models.NodeWorkload
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			found, err := models.First[models.NodeWorkload](u.Ctx, "id", "preview_of_id=$1 AND pull_request_id=$2", parent.ID, event.Number)
			preview = found
			return err
		}); err != nil {
			return result, err
		}
		if preview == nil {
			result.Status, result.Message = "skipped", "This pull request has no preview."
			return result, nil
		}
		if preview.DesiredState == "removed" {
			result.Status, result.Message, result.PreviewUUID = "skipped", "The preview is already being removed.", preview.UUID
			return result, nil
		}
		if err := Remove(ctx, s, preview, nil, nil); err != nil {
			return result, err
		}
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			return u.Audit("webhook.preview.removed", contextMap(preview))
		}); err != nil {
			return result, err
		}
		result.Status, result.Message, result.PreviewUUID = "success", "Preview removed.", preview.UUID
		return result, nil
	}

	var skipReason *string
	setSkip := func(reason string) { skipReason = &reason }
	switch {
	case !CanHavePreviews(parent):
		setSkip("Only a Git application can have previews.")
	case !parent.PreviewDeploymentsEnabled:
		setSkip("Preview deployments are off for this application.")
	case event.Refusal != nil:
		skipReason = event.Refusal
	case event.FromFork && !parent.ForkPreviewDeploymentsEnabled:
		setSkip("The pull request is from a fork, and preview deployments of forks are off for this application.")
	case event.SkipDeploy:
		setSkip("The pull request title or its head commit contains [skip cd] or [skip ci].")
	case strings.TrimSpace(text(parent.WatchPaths)) != "":
		files, known := changedFiles()
		normalized := gitevents.NormalizeWatchPaths(text(parent.WatchPaths))
		if normalized != "" && known && !gitevents.MatchesWatchPaths(files, normalized) {
			setSkip("Changed files do not match watch paths.")
		}
	}
	if skipReason != nil {
		result.Status, result.Message = "skipped", *skipReason
		return result, nil
	}

	if event.CommitSHA != nil {
		var existing *models.NodeWorkload
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			found, err := models.First[models.NodeWorkload](u.Ctx, "id", "preview_of_id=$1 AND pull_request_id=$2", parent.ID, event.Number)
			existing = found
			return err
		}); err != nil {
			return result, err
		}
		if existing != nil {
			older, err := isOlderPreviewCommit(ctx, s, existing.ID, *event.CommitSHA, event.BeforeSHA)
			if err != nil {
				return result, err
			}
			if older {
				result.Status, result.Message, result.PreviewUUID = "skipped", OlderCommit, existing.UUID
				return result, nil
			}
		}
	}

	deployed, err := Deploy(ctx, s, parent, DeployOptions{
		PullRequestID: event.Number, CommitSHA: event.CommitSHA, Ref: event.Ref, URL: event.URL, FromFork: event.FromFork,
	})
	if err != nil {
		if result.Status, result.Message = "failed", Reason(err); result.Message == "" {
			return result, err
		}
		return result, nil
	}
	result.PreviewUUID, result.BuildUUID = deployed.Preview.UUID, deployed.Build.UUID
	if !deployed.BuildCreated {
		result.Status, result.Message = "skipped", "A build of this commit is already running."
		return result, nil
	}
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		context := contextMap(deployed.Preview)
		context.Set("build_uuid", deployed.Build.UUID)
		if event.CommitSHA != nil {
			context.Set("commit", *event.CommitSHA)
		} else {
			context.Set("commit", nil)
		}
		context.Set("from_fork", event.FromFork)
		return u.Audit("webhook.preview.queued", context)
	}); err != nil {
		return result, err
	}
	result.Status, result.Message, result.DomainError = "success", "Preview build queued.", deployed.DomainError
	return result, nil
}

func isOlderPreviewCommit(ctx context.Context, s *apiwrite.Service, previewID int64, commit string, before *string) (bool, error) {
	var older bool
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		latest, err := models.First[models.NodeBuild](u.Ctx, "id DESC", "node_workload_id=$1 AND commit_sha IS NOT NULL", previewID)
		if err != nil || latest == nil {
			return err
		}
		if text(latest.CommitSha) == commit || before != nil && *before == text(latest.CommitSha) {
			return nil
		}
		older, err = models.Exists[models.NodeBuild](u.Ctx, "node_workload_id=$1 AND commit_sha=$2 AND id<$3", previewID, commit, latest.ID)
		return err
	})
	return older, err
}

// Reason is the text of an error that the user can see, or "" for an internal error.
func Reason(err error) string {
	if refused, ok := errors.AsType[*workload.Refusal](err); ok {
		return refused.Message
	}
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return invalid.Errors.First()
	}
	if failed, ok := errors.AsType[*gitsource.Error](err); ok {
		return failed.Message
	}
	return ""
}

// commentBuildPath is route('project.cluster-application.build.show', params, false).
func commentBuildPath(projectUUID, environmentUUID, workloadUUID, buildUUID string) string {
	return "/project/" + projectUUID + "/environment/" + environmentUUID + "/cluster-application/" + workloadUUID + "/builds/" + buildUUID
}

func commentLogsPath(projectUUID, environmentUUID, workloadUUID string) string {
	return "/project/" + projectUUID + "/environment/" + environmentUUID + "/cluster-application/" + workloadUUID + "/logs"
}

func numberText(n int64) string { return strconv.FormatInt(n, 10) }
