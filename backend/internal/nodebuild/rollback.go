package nodebuild

import (
	"context"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodeimage"
	"app/internal/workload"
	"app/models"
)

// Rollback rolls a cluster application back to the image of an earlier revision or deployment. A local image that no server can give is
// built again from the succeeded build with that image.
//
// The caller loads the workload with the team of the user and checks clusternode.AllowsWorkload with the level Deploy. Errors for the
// user are a *workload.Refusal.
func Rollback(ctx context.Context, s *apiwrite.Service, workloadID, revisionID int64, deploymentID *int64, actor clusternode.Actor, requester *int64) (*Deployed, error) {
	var earlier *models.NodeBuild
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		target, err := workload.CheckRollback(u, s.Crypt, workloadID, revisionID, deploymentID)
		if err != nil || !nodeimage.Local(target.Image) {
			return err
		}
		available, err := nodeimage.Available(u.Ctx, target.Workload, target.Image)
		if err != nil || available {
			return err
		}
		earlier, err = buildOf(u.Ctx, target.Workload, target.Revision)
		return err
	})
	if err != nil {
		return nil, err
	}
	if earlier != nil {
		build, err := Rebuild(ctx, s, earlier, actor, requester)
		if err != nil {
			return nil, err
		}
		return &Deployed{Build: build}, nil
	}
	deployment, err := workload.Rollback(ctx, s, workloadID, revisionID, deploymentID, requester)
	if err != nil {
		return nil, err
	}
	return &Deployed{Deployment: deployment}, nil
}

// buildOf is RollbackNodeWorkload::buildOf(): the succeeded build with the image of the revision.
func buildOf(ctx context.Context, workload *models.NodeWorkload, revision *models.NodeWorkloadRevision) (*models.NodeBuild, error) {
	condition, args := "node_workload_id=$1 AND status=$2", []any{workload.ID, Succeeded}
	if nodeimage.Local(text(revision.Image)) {
		condition += " AND image=$3"
		args = append(args, text(revision.Image))
	} else {
		digest := text(revision.Image)
		if _, after, found := strings.Cut(digest, "@"); found {
			digest = after
		}
		condition += " AND image_digest=$3"
		args = append(args, digest)
	}
	build, err := models.First[models.NodeBuild](ctx, "id DESC", condition, args...)
	if err != nil {
		return nil, err
	}
	if build == nil || UsesGit(build.SourceType) && text(build.CommitSha) == "" {
		return nil, refuse("No server keeps the image of this revision anymore, and Coolify cannot build it again because it does not know the commit that it was built from.")
	}
	return build, nil
}
