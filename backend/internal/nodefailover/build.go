package nodefailover

import (
	"context"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodeimage"
	"app/internal/nodenetwork"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

const (
	sourceDockerfile = "dockerfile"
	sourceRailpack   = "railpack"
	sourceStatic     = "static"
	sourceInline     = "dockerfile_inline"
	sourceImage      = "image"
)

func usesGit(source string) bool {
	return source != sourceImage && source != sourceInline
}

func imageText(image *string) string {
	if image == nil {
		return ""
	}
	return *image
}

// buildOf is RollbackNodeWorkload::buildOf(): the succeeded build with the image of the revision.
func buildOf(ctx context.Context, workloadID int64, revision *models.NodeWorkloadRevision) (*models.NodeBuild, error) {
	image := imageText(revision.Image)
	condition, args := "node_workload_id=$1 AND status='succeeded'", []any{workloadID}
	if nodeimage.Local(image) {
		condition += " AND image=$2"
		args = append(args, image)
	} else {
		digest := image
		if _, after, found := strings.Cut(image, "@"); found {
			digest = after
		}
		condition += " AND image_digest=$2"
		args = append(args, digest)
	}
	build, err := models.First[models.NodeBuild](ctx, "id DESC", condition, args...)
	if err != nil {
		return nil, err
	}
	if build == nil || usesGit(build.SourceType) && (build.CommitSha == nil || strings.TrimSpace(*build.CommitSha) == "") {
		return nil, &workload.Refusal{Message: "No server keeps the image of this revision anymore, and Coolify cannot build it again because it does not know the commit that it was built from."}
	}
	return build, nil
}

// hasOnlineSource is FetchNodeImage::hasOnlineSource(): the target built or ran the local image,
// or an online Node of its cluster built or ran it and reports image.serve.v1.
func hasOnlineSource(ctx context.Context, s *apiwrite.Service, target *models.Node, revision *models.NodeWorkloadRevision) (bool, error) {
	if target.NodeClusterID == nil {
		return false, nil
	}
	image := imageText(revision.Image)
	const revisions = "SELECT id FROM node_workload_revisions WHERE node_workload_id=$1 AND image=$2"
	build, err := models.First[models.NodeBuild](ctx, "id DESC", "node_workload_id=$1 AND image=$2 AND status='succeeded'", revision.NodeWorkloadID, image)
	if err != nil {
		return false, err
	}
	if build != nil && build.NodeID != nil && *build.NodeID == target.ID {
		return true, nil
	}
	ranTarget, err := models.Exists[models.NodeOperation](ctx, `node_id=$1 AND status='succeeded'
 AND command_type IN ('workload.deploy.v1','workload.move.v1') AND node_workload_revision_id IN (`+revisions+`)`,
		target.ID, revision.NodeWorkloadID, image)
	if err != nil || ranTarget {
		return ranTarget, err
	}
	ids := map[int64]bool{}
	if build != nil && build.NodeID != nil {
		ids[*build.NodeID] = true
	}
	ran, err := models.Select[int64](ctx, `SELECT node_id FROM node_operations
 WHERE command_type IN ('workload.deploy.v1','workload.move.v1') AND status='succeeded'
 AND node_workload_revision_id IN (`+revisions+`)`, revision.NodeWorkloadID, image)
	if err != nil {
		return false, err
	}
	for _, id := range ran {
		if id != nil {
			ids[*id] = true
		}
	}
	containers, err := models.Select[int64](ctx, `SELECT node_id FROM node_containers
 WHERE node_workload_revision_id IN (`+revisions+`)`, revision.NodeWorkloadID, image)
	if err != nil {
		return false, err
	}
	for _, id := range containers {
		if id != nil {
			ids[*id] = true
		}
	}
	if len(ids) == 0 {
		return false, nil
	}
	nodes, err := models.List[models.Node](ctx, "id", "node_cluster_id=$1 AND team_id=$2", *target.NodeClusterID, target.TeamID)
	if err != nil {
		return false, err
	}
	for _, node := range nodes {
		if node.ID == target.ID || !ids[node.ID] || !nodenetwork.Connected(node) || clusteradmin.IsOffline(node) {
			continue
		}
		if supported, _ := clusternode.Supports(node, protocol.CapabilityImageServe); supported {
			return true, nil
		}
	}
	return false, nil
}

// startRebuild is StartNodeBuild::run() for a rebuild of the same commit with failoverSource: it
// queues a build that skips the deploy, because the failover moves the workload after the build.
func startRebuild(ctx context.Context, s *apiwrite.Service, source *models.Node, workloadRow *models.NodeWorkload, revision *models.NodeWorkloadRevision) error {
	clusterID := source.NodeClusterID
	if clusterID == nil {
		return errors.New("the server of the build is not in a cluster")
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		if _, err := models.Lock[models.NodeCluster](u.Ctx, *clusterID); err != nil {
			return err
		}
		locked, err := models.Lock[models.NodeWorkload](u.Ctx, workloadRow.ID)
		if err != nil {
			return err
		}
		if locked == nil {
			return &workload.Refusal{Message: "The application no longer exists."}
		}
		active, err := models.Exists[models.NodeBuild](u.Ctx, "node_workload_id=$1 AND status IN ('queued','running')", locked.ID)
		if err != nil {
			return err
		}
		if active {
			return &workload.Refusal{Message: "A build of this application is running. Wait for it or cancel it, then roll back again."}
		}
		waiting, err := models.Count[models.NodeBuild](u.Ctx, "node_cluster_id=$1 AND status='queued' AND started_at IS NULL", *clusterID)
		if err != nil {
			return err
		}
		if waiting >= 50 {
			return &workload.Refusal{Message: "The build queue of this cluster is full. Wait for a build to end, or cancel a waiting build."}
		}
		earlier, err := buildOf(u.Ctx, locked.ID, revision)
		if err != nil {
			return err
		}
		build, err := models.Create[models.NodeBuild](u.Ctx, apiwrite.M(
			"node_cluster_id", *clusterID,
			"node_workload_id", locked.ID,
			"requested_by_user_id", nil,
			"source_type", earlier.SourceType,
			"git_repository", earlier.GitRepository,
			"git_branch", earlier.GitBranch,
			"base_directory", earlier.BaseDirectory,
			"dockerfile_location", earlier.DockerfileLocation,
			"commit_sha", earlier.CommitSha,
			"dockerfile", earlier.Dockerfile,
			"skip_deploy", true,
			"failover_source_node_id", source.ID,
			"status", "queued",
		))
		if err != nil {
			return err
		}
		class := `App\Jobs\DeployDockerfileWorkloadJob`
		if build.SourceType == sourceRailpack || build.SourceType == sourceStatic {
			class = `App\Jobs\DeployRailpackWorkloadJob`
		}
		u.Dispatch(handoff.Job{Class: class, Args: handoff.Args{"buildId": build.ID}})
		return nil
	})
}
