package workload

import (
	"context"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/models"
	"go.laravel.com/crypt"
)

// RollbackTarget is the checked input of a rollback.
type RollbackTarget struct {
	Workload *models.NodeWorkload
	Revision *models.NodeWorkloadRevision
	Image    string
}

// DeployedImage is NodeOperation::deployedImage(): the image of a revision, pinned to the digest of the deployment when Coolify knows it.
func DeployedImage(revision *models.NodeWorkloadRevision, operation *models.NodeOperation) string {
	if revision == nil || revision.Image == nil {
		return ""
	}
	image := *revision.Image
	if operation == nil {
		return image
	}
	digest := apiwrite.String(object(&operation.Request).Get("image_digest"))
	if digest != "" && !strings.Contains(image, "@") {
		return withDigest(image, digest)
	}
	return image
}

// withDigest is NodeImages::withDigest().
func withDigest(image, digest string) string {
	name, _, _ := strings.Cut(image, "@")
	if colon := strings.LastIndex(name, ":"); colon > strings.LastIndex(name, "/") {
		name = name[:colon]
	}
	return name + "@" + digest
}

// RunningImages is RollbackNodeWorkload::runningImages(): the image of the latest revision and the image that its last successful deployment ran.
func RunningImages(ctx context.Context, workload *models.NodeWorkload) ([]string, error) {
	current, err := latestRevision(ctx, workload.ID)
	if err != nil || current == nil {
		return nil, err
	}
	operation, err := models.First[models.NodeOperation](ctx, "id DESC",
		"node_workload_revision_id=$1 AND command_type=$2 AND status=$3", current.ID, deployCommand, clusternode.Succeeded)
	if err != nil {
		return nil, err
	}
	running := text(current.Image)
	out := []string{}
	if running != "" {
		out = append(out, running)
	}
	if operation != nil {
		if deployed := DeployedImage(current, operation); deployed != "" && !slices.Contains(out, deployed) {
			out = append(out, deployed)
		}
	}
	return out, nil
}

// TargetImage is RollbackNodeWorkload::targetImage(): the image of the revision, pinned to the digest of the selected deployment or else
// the last successful deployment of the revision with a known digest.
func TargetImage(ctx context.Context, revision *models.NodeWorkloadRevision, deployment *models.NodeOperation) (string, error) {
	if deployment != nil {
		if image := DeployedImage(revision, deployment); image != "" {
			return image, nil
		}
		return text(revision.Image), nil
	}
	pinned, err := models.First[models.NodeOperation](ctx, "id DESC",
		"node_workload_revision_id=$1 AND command_type=$2 AND status=$3 AND request->>'image_digest' IS NOT NULL",
		revision.ID, deployCommand, clusternode.Succeeded)
	if err != nil {
		return "", err
	}
	if pinned != nil {
		if image := DeployedImage(revision, pinned); image != "" {
			return image, nil
		}
	}
	return text(revision.Image), nil
}

// Rollback makes a revision with the image of an earlier revision and the current settings, variables, and secrets, and deploys it with
// the pull policy missing. The checks and both writes are one transaction, so a refused deployment leaves no new revision.
//
// The caller loads the workload with the team of the user and checks clusternode.AllowsWorkload with the level Deploy. Errors for the
// user are a *Refusal.
func Rollback(ctx context.Context, s *apiwrite.Service, workloadID, revisionID int64, deploymentID, requester *int64) (*Deployment, error) {
	var deployment *Deployment
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		workload, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
		if err != nil {
			return err
		}
		if workload == nil {
			return refuse("The application no longer exists.")
		}
		node, cluster, err := rollbackPlacement(u.Ctx, workload)
		if err != nil {
			return err
		}
		lockedNode, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		lockedWorkload, err := models.Lock[models.NodeWorkload](u.Ctx, workload.ID)
		if err != nil {
			return err
		}
		if lockedNode == nil || lockedWorkload == nil || lockedNode.TeamID != lockedWorkload.TeamID {
			return refuse("The application is not placed on a server.")
		}
		target, err := checkRollback(u, lockedWorkload, revisionID, deploymentID)
		if err != nil {
			return err
		}
		if err := checkRollbackNode(u, s.Crypt, lockedNode, cluster, lockedWorkload, target); err != nil {
			return err
		}
		if _, err := prepareRevision(u, s.Crypt, lockedWorkload, &target.Image); err != nil {
			return err
		}
		deployment, err = queueDeployment(u, s.Crypt, request{workload: lockedWorkload.ID, requester: requester, pull: "missing"})
		return err
	})
	return deployment, err
}

// CheckRollback validates a rollback without writing. The caller runs it in a transaction.
func CheckRollback(u *apiwrite.Unit, key *crypt.Encrypter, workloadID, revisionID int64, deploymentID *int64) (*RollbackTarget, error) {
	workload, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
	if err != nil {
		return nil, err
	}
	if workload == nil {
		return nil, refuse("The application no longer exists.")
	}
	target, err := checkRollback(u, workload, revisionID, deploymentID)
	if err != nil {
		return nil, err
	}
	node, cluster, err := rollbackPlacement(u.Ctx, workload)
	if err != nil {
		return nil, err
	}
	if err := checkRollbackNode(u, key, node, cluster, workload, target); err != nil {
		return nil, err
	}
	return target, nil
}

func checkRollback(u *apiwrite.Unit, workload *models.NodeWorkload, revisionID int64, deploymentID *int64) (*RollbackTarget, error) {
	revision, err := models.First[models.NodeWorkloadRevision](u.Ctx, "", "id=$1", revisionID)
	if err != nil {
		return nil, err
	}
	if revision == nil || revision.NodeWorkloadID != workload.ID {
		return nil, refuse("This revision does not belong to this application.")
	}
	var deployment *models.NodeOperation
	if deploymentID != nil {
		if deployment, err = models.First[models.NodeOperation](u.Ctx, "", "id=$1", *deploymentID); err != nil {
			return nil, err
		}
		if deployment == nil || deployment.NodeWorkloadID == nil || *deployment.NodeWorkloadID != workload.ID ||
			deployment.NodeWorkloadRevisionID == nil || *deployment.NodeWorkloadRevisionID != revision.ID ||
			deployment.CommandType != deployCommand || deployment.Status != clusternode.Succeeded {
			return nil, refuse("Only a successful deployment of this application can be rolled back to.")
		}
	}
	// An older database image can fail to read data that a newer one wrote, and volume data is not rolled back.
	if IsDatabase(workload) {
		return nil, refuse("A database cannot be rolled back. Restore a backup instead.")
	}
	image, err := TargetImage(u.Ctx, revision, deployment)
	if err != nil {
		return nil, err
	}
	running, err := RunningImages(u.Ctx, workload)
	if err != nil {
		return nil, err
	}
	if len(running) == 0 || slices.Contains(running, image) {
		return nil, refuse("This revision runs the current image. Deploy the application to apply other changes.")
	}
	return &RollbackTarget{Workload: workload, Revision: revision, Image: image}, nil
}

func rollbackPlacement(ctx context.Context, workload *models.NodeWorkload) (*models.Node, *models.NodeCluster, error) {
	placed, err := placements(ctx, "node_workload_id=$1", workload.ID)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case len(placed) == 0:
		return nil, nil, refuse("This application has no server. Move it to a server first.")
	case len(placed) > 1:
		return nil, nil, refuse("The application has more than one replica. This version of Coolify cannot deploy that to a cluster yet.")
	}
	node, err := models.FirstOwned[models.Node](ctx, workload.TeamID, "", "id=$2", placed[0].Node)
	if err != nil {
		return nil, nil, err
	}
	if node == nil {
		return nil, nil, refuse("The application is not placed on a server.")
	}
	var cluster *models.NodeCluster
	if node.NodeClusterID != nil {
		if cluster, err = models.First[models.NodeCluster](ctx, "", "id=$1", *node.NodeClusterID); err != nil {
			return nil, nil, err
		}
	}
	return node, cluster, nil
}

func checkRollbackNode(u *apiwrite.Unit, key *crypt.Encrypter, node *models.Node, cluster *models.NodeCluster, workload *models.NodeWorkload, target *RollbackTarget) error {
	if node.TeamID != workload.TeamID {
		return refuse("The application is not placed on a server.")
	}
	if err := accepts(u.Ctx, key, cluster, node, workload, u.Now()); err != nil {
		return err
	}
	_, err := imageLogin(u, key, node, workload, target.Image)
	return err
}
