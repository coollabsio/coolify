// Package nodebuild builds the image of a cluster application from a Git repository or a Dockerfile, on a builder Node of its cluster
// (decisions 0006 and 0035). The build waits in the queue of the cluster for a free builder. A build that succeeded makes a revision,
// which workload deploys.
//
// No function here checks a session. The comment of each exported function says what its caller must check.
package nodebuild

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
)

// The states of a build.
const (
	Queued    = "queued"
	Running   = "running"
	Succeeded = "succeeded"
	Failed    = "failed"
	Cancelled = "cancelled"
)

// The source types of an application. "image" is not built.
const (
	Dockerfile = "dockerfile"
	Railpack   = "railpack"
	Static     = "static"
	Inline     = "dockerfile_inline" // The user pasted the Dockerfile, so there is no repository.
)

const active = "status IN ('queued','running')"

// waiting are the builds that need a free builder, in the order of id.
const waiting = "node_cluster_id=$1 AND status='queued' AND node_id IS NULL AND builder_queued_at IS NOT NULL"

// maxWaiting is how many builds of a cluster can wait.
const maxWaiting = 50

// Builds tells whether Coolify builds the image of the application.
func Builds(w *models.NodeWorkload) bool { return w.SourceType != "image" }

// UsesGit tells whether the source is a repository.
func UsesGit(sourceType string) bool {
	return sourceType == Dockerfile || sourceType == Railpack || sourceType == Static
}

func Active(build *models.NodeBuild) bool { return build.Status == Queued || build.Status == Running }

func refuse(format string, args ...any) error {
	return &workload.Refusal{Message: fmt.Sprintf(format, args...)}
}

func text(value *string) string { return phpvalue.OrEmpty(value) }

func optional(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func job(build *models.NodeBuild) handoff.Job {
	class := `App\Jobs\DeployDockerfileWorkloadJob`
	if build.SourceType == Railpack || build.SourceType == Static {
		class = `App\Jobs\DeployRailpackWorkloadJob`
	}
	return handoff.Job{Class: class, Args: handoff.Args{"buildId": build.ID}}
}

// queueJob starts the builds that got a free builder.
func queueJob() handoff.Job { return handoff.Job{Class: `App\Jobs\ProcessNodeBuildQueueJob`} }

// Push is a pushed commit from a webhook.
type Push struct {
	Commit string
	Before string    // The head of the branch before the push, or "".
	At     time.Time // The time of the commit, or zero.
}

// ErrOlder refuses the late webhook of an older commit.
var ErrOlder = &workload.Refusal{Message: "This commit is older than the latest pushed commit of this application. It was not built."}

// Start queues a build of the current source, and deploys it when it succeeds. The active build of the application is returned instead
// of a second one; created tells which.
//
// The caller loads the workload with the team of the user and checks clusternode.AllowsWorkload with the level Deploy. Errors for the
// user are a *workload.Refusal.
func Start(ctx context.Context, s *apiwrite.Service, id int64, actor clusternode.Actor, requester *int64) (build *models.NodeBuild, created bool, err error) {
	return start(ctx, s, id, func(u *apiwrite.Unit, w *models.NodeWorkload, cluster int64, current []*models.NodeBuild) (*apiwrite.Map, error) {
		if len(current) > 0 {
			build = current[len(current)-1]
			return nil, nil
		}
		if err := mayBuild(u.Ctx, actor, cluster); err != nil {
			return nil, err
		}
		values, err := sourceValues(w)
		if err == nil {
			values.Set("requested_by_user_id", requester)
		}
		return values, err
	}, &build)
}

// StartPush queues a build of a pushed commit. It waits for the running build of the application. The settings of the application tell
// which older push builds it cancels; a build of a user is never cancelled. The active build of the same commit is returned instead of a
// second one.
//
// The caller checks the signature of the webhook, the repository, the branch, and the automatic deployment setting. It calls this without
// an open transaction. ErrOlder and other refusals are texts for the reply.
func StartPush(ctx context.Context, s *apiwrite.Service, id int64, push Push) (build *models.NodeBuild, created bool, err error) {
	return start(ctx, s, id, func(u *apiwrite.Unit, w *models.NodeWorkload, _ int64, current []*models.NodeBuild) (*apiwrite.Map, error) {
		values, err := sourceValues(w)
		if err != nil {
			return nil, err
		}
		if push.Commit != "" {
			if at := slices.IndexFunc(current, func(other *models.NodeBuild) bool { return text(other.CommitSha) == push.Commit }); at >= 0 {
				build = current[at]
				return nil, nil
			}
			if older, err := isOlder(u.Ctx, w.ID, push); err != nil {
				return nil, err
			} else if older {
				return nil, ErrOlder
			}
			values.Set("commit_sha", push.Commit) // It wins over the pinned commit.
		}
		kept := 0
		for _, other := range current {
			if other.IsWebhook && (w.IsAutoCancelBuildingDeploymentsEnabled || w.IsAutoCancelQueuedDeploymentsEnabled && other.IsWaiting) {
				if _, err := stop(u, other.ID, Cancelled, "Cancelled by a newer push."); err != nil {
					return nil, err
				}
			} else {
				kept++
			}
		}
		values.Set("is_webhook", true)
		values.Set("is_waiting", kept > 0)
		return values, nil
	}, &build)
}

// Rebuild runs an earlier build again, from the same commit, for a rollback to an image that no server keeps. The caller checks the same
// as for Start.
func Rebuild(ctx context.Context, s *apiwrite.Service, earlier *models.NodeBuild, actor clusternode.Actor, requester *int64) (build *models.NodeBuild, err error) {
	build, _, err = start(ctx, s, earlier.NodeWorkloadID, func(u *apiwrite.Unit, _ *models.NodeWorkload, cluster int64, current []*models.NodeBuild) (*apiwrite.Map, error) {
		if len(current) > 0 {
			return nil, refuse("A build of this application is running. Wait for it or cancel it, then roll back again.")
		}
		return apiwrite.M("requested_by_user_id", requester, "source_type", earlier.SourceType, "git_repository", earlier.GitRepository, "git_branch", earlier.GitBranch,
			"commit_sha", earlier.CommitSha, "base_directory", earlier.BaseDirectory, "dockerfile_location", earlier.DockerfileLocation,
			"dockerfile", earlier.Dockerfile), mayBuild(u.Ctx, actor, cluster)
	}, &build)
	return build, err
}

// StartForStack queues a build of a service at the commit of a stack deployment, which deploys the service after all its builds. It takes an
// active build of the same commit and cancels the builds of other commits, because they would deploy other code.
func StartForStack(ctx context.Context, s *apiwrite.Service, id int64, commit string, deployment int64, requester *int64) (build *models.NodeBuild, err error) {
	build, _, err = start(ctx, s, id, func(u *apiwrite.Unit, w *models.NodeWorkload, cluster int64, current []*models.NodeBuild) (*apiwrite.Map, error) {
		if requester != nil {
			actor, err := member(u, *requester, w.TeamID)
			if err != nil {
				return nil, err
			}
			if err := mayBuild(u.Ctx, actor, cluster); err != nil {
				return nil, err
			}
		}
		for _, other := range current {
			if text(other.CommitSha) == commit && build == nil {
				build = other
			} else if _, err := stop(u, other.ID, Cancelled, "Cancelled by a stack deployment of another commit."); err != nil {
				return nil, err
			}
		}
		if build != nil {
			if err := models.Update(u.Ctx, build, apiwrite.M("node_stack_deployment_id", deployment, "skip_deploy", true)); err != nil {
				return nil, err
			}
			return nil, startNext(u, id) // It can wait for a build that this cancelled.
		}
		values, err := sourceValues(w)
		if err != nil {
			return nil, err
		}
		values.Set("commit_sha", commit)
		values.Set("requested_by_user_id", requester)
		values.Set("skip_deploy", true)
		values.Set("node_stack_deployment_id", deployment)
		return values, nil
	}, &build)
	return build, err
}

// StartPreview queues a build of the preview of a pull request, at commit or, when it is empty, at the head of the pull request. Only the
// newest commit matters, so it cancels the builds of other commits. The active build of the same commit is returned instead of a second one.
//
// The caller checks the same as for Start, or for a webhook the same as for StartPush: then actor and requester are nil.
func StartPreview(ctx context.Context, s *apiwrite.Service, id int64, commit string, actor clusternode.Actor, requester *int64) (build *models.NodeBuild, created bool, err error) {
	return start(ctx, s, id, func(u *apiwrite.Unit, w *models.NodeWorkload, cluster int64, current []*models.NodeBuild) (*apiwrite.Map, error) {
		if commit != "" {
			if at := slices.IndexFunc(current, func(other *models.NodeBuild) bool { return text(other.CommitSha) == commit }); at >= 0 {
				build = current[at]
				return nil, nil
			}
		}
		if requester != nil {
			if err := mayBuild(u.Ctx, actor, cluster); err != nil {
				return nil, err
			}
		}
		values, err := sourceValues(w)
		if err != nil {
			return nil, err
		}
		reason := "Cancelled by a newer commit of the pull request."
		if commit == "" {
			reason = "Cancelled by a new deploy of the pull request."
		}
		for _, other := range current {
			if _, err := stop(u, other.ID, Cancelled, reason); err != nil {
				return nil, err
			}
		}
		values.Set("commit_sha", optional(commit))
		values.Set("requested_by_user_id", requester)
		return values, nil
	}, &build)
}

// CancelAll ends the active builds of an application that goes away. The caller holds the lock of the workload.
func CancelAll(u *apiwrite.Unit, workload int64, reason string) error {
	current, err := models.List[models.NodeBuild](u.Ctx, "id", "node_workload_id=$1 AND "+active, workload)
	if err != nil {
		return err
	}
	for _, build := range current {
		if _, err := stop(u, build.ID, Cancelled, reason); err != nil {
			return err
		}
	}
	return nil
}

// RemovePreview cancels the builds of a preview and queues its removal, with its volumes. The caller checks the level Delete.
func RemovePreview(u *apiwrite.Unit, preview *models.NodeWorkload, requester *int64) error {
	if _, err := models.Lock[models.NodeWorkload](u.Ctx, preview.ID); err != nil {
		return err
	}
	if err := CancelAll(u, preview.ID, "Cancelled because the preview is removed."); err != nil {
		return err
	}
	if preview.GitHubAppID != nil && preview.PullRequestCommentID != nil {
		u.Dispatch(handoff.Job{Class: `App\Jobs\DeleteNodePreviewCommentJob`, Queue: "high", Args: handoff.Args{
			"githubAppId": *preview.GitHubAppID, "repository": gitsource.Slug(text(preview.GitRepository)), "commentId": *preview.PullRequestCommentID,
		}})
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\DeleteNodeWorkloadJob`, Queue: "high", Args: handoff.Args{
		"workloadId": preview.ID, "requestedById": requester, "deleteFromCoolifyOnly": false, "deleteVolumes": true,
	}})
	return nil
}

// start stores the build that choose gives, in a transaction with the locks of the cluster and the workload. choose gets the active builds,
// the oldest first. Without values, choose has set build to an active one.
func start(ctx context.Context, s *apiwrite.Service, id int64, choose func(u *apiwrite.Unit, w *models.NodeWorkload, cluster int64, current []*models.NodeBuild) (*apiwrite.Map, error), build **models.NodeBuild) (_ *models.NodeBuild, created bool, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		cluster, err := clusterOf(u.Ctx, id)
		if err != nil {
			return err
		}
		// The lock of the cluster is the lock of its queue.
		if _, err := models.Lock[models.NodeCluster](u.Ctx, cluster); err != nil {
			return err
		}
		w, err := models.Lock[models.NodeWorkload](u.Ctx, id)
		if err != nil {
			return err
		}
		if w == nil {
			return refuse("The application no longer exists.")
		}
		current, err := models.List[models.NodeBuild](u.Ctx, "id", "node_workload_id=$1 AND "+active, w.ID)
		if err != nil {
			return err
		}
		values, err := choose(u, w, cluster, current)
		if err != nil || values == nil {
			return err
		}
		count, err := models.Count[models.NodeBuild](u.Ctx, "node_cluster_id=$1 AND status='queued' AND started_at IS NULL", cluster)
		if err != nil {
			return err
		}
		if count >= maxWaiting {
			return refuse("The build queue of this cluster is full. Wait for a build to end, or cancel a waiting build.")
		}
		values.Set("node_workload_id", w.ID)
		values.Set("node_cluster_id", cluster)
		values.Set("status", Queued)
		if *build, err = models.Create[models.NodeBuild](u.Ctx, values); err != nil {
			return err
		}
		created = true
		if (*build).IsWaiting {
			return note(u, (*build).ID, "Waiting for the running build of this application.")
		}
		u.Dispatch(job(*build))
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return *build, created, nil
}

// sourceValues are the columns of a build of the current source.
func sourceValues(w *models.NodeWorkload) (*apiwrite.Map, error) {
	switch {
	case !Builds(w):
		return nil, refuse("This application has no source to build.")
	case UsesGit(w.SourceType) && (text(w.GitRepository) == "" || text(w.GitBranch) == ""):
		return nil, refuse("This application has no Git source to build.")
	case w.SourceType == Inline && text(w.Dockerfile) == "":
		return nil, refuse("This application has no Dockerfile to build.")
	}
	branch, commit := w.GitBranch, w.GitCommitSha
	if w.PreviewOfID != nil { // Its git_branch is the base branch, and it has no pinned commit.
		commit = nil
		if text(w.PullRequestRef) != "" {
			branch = w.PullRequestRef
		}
	}
	return apiwrite.M("source_type", w.SourceType, "git_repository", w.GitRepository, "git_branch", branch, "commit_sha", commit,
		"base_directory", w.BaseDirectory, "dockerfile_location", w.DockerfileLocation, "dockerfile", w.Dockerfile), nil
}

// isOlder tells whether a push comes after the push of a newer commit: its commit was built before the latest one, or it was made before
// that build was queued. A push on top of the latest build, such as a forced push back to an old commit, is never older.
func isOlder(ctx context.Context, workload int64, push Push) (bool, error) {
	const pushed = "node_workload_id=$1 AND is_webhook AND commit_sha IS NOT NULL"
	latest, err := models.First[models.NodeBuild](ctx, "id DESC", pushed, workload)
	if err != nil || latest == nil || text(latest.CommitSha) == push.Commit || push.Before != "" && text(latest.CommitSha) == push.Before {
		return false, err
	}
	built, err := models.Exists[models.NodeBuild](ctx, pushed+" AND commit_sha=$2 AND id<$3", workload, push.Commit, latest.ID)
	return built || !push.At.IsZero() && latest.CreatedAt != nil && push.At.Before(*latest.CreatedAt), err
}

func clusterOf(ctx context.Context, workload int64) (int64, error) {
	node, err := models.First[models.Node](ctx, "id", "node_cluster_id IS NOT NULL AND id IN (SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1)", workload)
	switch {
	case err != nil:
		return 0, err
	case node == nil:
		return 0, refuse("The application is not placed on a cluster server.")
	}
	return *node.NodeClusterID, nil
}

// Cancel ends a build that did not end yet. The job of a running build sees it in some seconds and removes the build container.
//
// The caller loads the build through its workload and checks clusternode.AllowsWorkload with the level Deploy.
func Cancel(ctx context.Context, s *apiwrite.Service, id int64) (cancelled bool, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		cancelled, err = CancelIn(u, id)
		return err
	})
	return cancelled, err
}

// CancelIn is Cancel in the transaction of the caller.
func CancelIn(u *apiwrite.Unit, id int64) (cancelled bool, err error) {
	return end(u, id, Cancelled, "Cancelled by a user.")
}

// end stores the final state, unless the build has one. The next builds can start then, and the team hears of a failure.
func end(u *apiwrite.Unit, id int64, status, reason string) (bool, error) {
	build, err := models.First[models.NodeBuild](u.Ctx, "", "id=$1", id)
	if err != nil || build == nil {
		return false, err
	}
	if _, err := models.Lock[models.NodeWorkload](u.Ctx, build.NodeWorkloadID); err != nil { // startNext needs it, and it comes before the build.
		return false, err
	}
	ended, err := stop(u, id, status, reason)
	if err != nil || !ended {
		return false, err
	}
	if status == Failed {
		workload.NotifyFailedBuild(u, build)
	}
	return true, startNext(u, build.NodeWorkloadID)
}

// stop is end without the next build of the application.
func stop(u *apiwrite.Unit, id int64, status, reason string) (bool, error) {
	build, err := models.Lock[models.NodeBuild](u.Ctx, id)
	if err != nil || build == nil || !Active(build) {
		return false, err
	}
	u.Dispatch(queueJob())
	if err := workload.ContinueStack(u, build.NodeWorkloadID); err != nil {
		return false, err
	}
	return true, models.Update(u.Ctx, build, apiwrite.M("status", status, "finished_at", u.Now(), "builder_queued_at", nil,
		"error", optional(clusternode.Limit(reason, 2000))))
}

// startNext starts the push build that waits for the other builds of its application. The caller holds the lock of the workload.
func startNext(u *apiwrite.Unit, workload int64) error {
	current, err := models.List[models.NodeBuild](u.Ctx, "is_waiting, id", "node_workload_id=$1 AND "+active, workload)
	if err != nil || len(current) == 0 || !current[0].IsWaiting {
		return err
	}
	u.Dispatch(job(current[0]))
	return models.Update(u.Ctx, current[0], apiwrite.M("is_waiting", false))
}

func fail(ctx context.Context, s *apiwrite.Service, id int64, reason string) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := end(u, id, Failed, reason)
		return err
	})
}

func note(u *apiwrite.Unit, build int64, line string) error {
	_, err := models.Create[models.NodeBuildLogLine](u.Ctx, apiwrite.M("node_build_id", build, "logged_at", u.Now(), "line", line))
	return err
}

// Position is the place of a build in the queue of its cluster. It is 0 when the build does not wait for a builder.
func Position(ctx context.Context, build *models.NodeBuild) (position, total int, err error) {
	if build.NodeClusterID == nil || build.BuilderQueuedAt == nil || build.NodeID != nil || build.Status != Queued {
		return 0, 0, nil
	}
	if total, err = models.Count[models.NodeBuild](ctx, waiting, *build.NodeClusterID); err != nil {
		return 0, 0, err
	}
	position, err = models.Count[models.NodeBuild](ctx, waiting+" AND id<=$2", *build.NodeClusterID, build.ID)
	return position, total, err
}

// member is the user who asked for the build, with the access of today. It is nil when the user left the team.
func member(u *apiwrite.Unit, user, team int64) (clusternode.Actor, error) {
	type row struct {
		Role   string  `db:"role"`
		Access *string `db:"access"`
	}
	rows, err := models.Select[row](u.Ctx, "SELECT role, access FROM team_user WHERE user_id=$1 AND team_id=$2", user, team)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	var grants []byte
	if rows[0].Access != nil {
		grants = []byte(*rows[0].Access)
	}
	return access.Member(user, team, rows[0].Role, grants), nil
}

// reasonFor gives the text of an error that the user can see.
func reasonFor(err error) string {
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return refusal.Message
	}
	return strings.TrimSpace(err.Error())
}
