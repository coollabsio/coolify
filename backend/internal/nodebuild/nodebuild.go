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
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/clusternode"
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

// Start queues a build of the current source, and deploys it when it succeeds. The active build of the application is returned instead
// of a second one; created tells which.
//
// The caller loads the workload with the team of the user and checks clusternode.AllowsWorkload with the level Deploy. Errors for the
// user are a *workload.Refusal.
func Start(ctx context.Context, s *apiwrite.Service, id int64, actor clusternode.Actor, requester *int64) (build *models.NodeBuild, created bool, err error) {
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
		switch {
		case w == nil:
			return refuse("The application no longer exists.")
		case !Builds(w):
			return refuse("This application has no source to build.")
		case UsesGit(w.SourceType) && (text(w.GitRepository) == "" || text(w.GitBranch) == ""):
			return refuse("This application has no Git source to build.")
		case w.SourceType == Inline && text(w.Dockerfile) == "":
			return refuse("This application has no Dockerfile to build.")
		}
		if build, err = models.First[models.NodeBuild](u.Ctx, "id DESC", "node_workload_id=$1 AND "+active, w.ID); err != nil || build != nil {
			return err
		}
		if err := mayBuild(u.Ctx, actor, cluster); err != nil {
			return err
		}
		count, err := models.Count[models.NodeBuild](u.Ctx, "node_cluster_id=$1 AND status='queued' AND started_at IS NULL", cluster)
		if err != nil {
			return err
		}
		if count >= maxWaiting {
			return refuse("The build queue of this cluster is full. Wait for a build to end, or cancel a waiting build.")
		}
		created = true
		build, err = models.Create[models.NodeBuild](u.Ctx, apiwrite.M("node_workload_id", w.ID, "node_cluster_id", cluster, "requested_by_user_id", requester,
			"source_type", w.SourceType, "git_repository", w.GitRepository, "git_branch", w.GitBranch, "commit_sha", w.GitCommitSha,
			"base_directory", w.BaseDirectory, "dockerfile_location", w.DockerfileLocation, "dockerfile", w.Dockerfile, "status", Queued))
		if err != nil {
			return err
		}
		u.Dispatch(job(build))
		return nil
	})
	return build, created, err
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

// end stores the final state, unless the build has one. The next builds can start then.
func end(u *apiwrite.Unit, id int64, status, reason string) (bool, error) {
	build, err := models.Lock[models.NodeBuild](u.Ctx, id)
	if err != nil || build == nil || !Active(build) {
		return false, err
	}
	u.Dispatch(queueJob())
	return true, models.Update(u.Ctx, build, apiwrite.M("status", status, "finished_at", u.Now(), "builder_queued_at", nil,
		"error", optional(clusternode.Limit(reason, 2000))))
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
