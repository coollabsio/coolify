package workload

import (
	"context"
	"errors"

	"app/internal/apiwrite"
	"app/internal/nodeimage"
	"app/internal/registrylogins"
	"app/models"
	"go.laravel.com/crypt"
)

// Publish makes the revision of an image that Coolify built. Before the first build, the application has no revision. The caller holds
// the lock of the workload.
func Publish(u *apiwrite.Unit, workload *models.NodeWorkload, image string) (*models.NodeWorkloadRevision, error) {
	current, err := latestRevision(u.Ctx, workload.ID)
	if err != nil {
		return nil, err
	}
	if workload.PreviewOfID != nil {
		return publishPreview(u, workload, image)
	}
	if current == nil {
		if _, err := createRevision(u, workload.ID, image, apiwrite.M("restart_policy", "unless-stopped"), nil, nil); err != nil {
			return nil, err
		}
	}
	return prepareRevision(u, u.Crypt, workload, &image)
}

// publishPreview makes the revision of a preview. It has the latest configuration of its application at each build (decision 0025),
// but its own mounts, health check and variables.
func publishPreview(u *apiwrite.Unit, preview *models.NodeWorkload, image string) (*models.NodeWorkloadRevision, error) {
	parent, err := latestRevision(u.Ctx, *preview.PreviewOfID)
	if err != nil {
		return nil, err
	}
	configuration := apiwrite.M()
	if parent != nil {
		if configuration, err = openMap(u.Crypt, &parent.Configuration); err != nil {
			return nil, err
		}
	}
	configuration.Delete("ports")
	if configuration.Len() == 0 {
		configuration.Set("restart_policy", "unless-stopped")
	}
	wanted, err := wantedFor(u, preview, image, configuration)
	if err != nil {
		return nil, err
	}
	return createRevision(u, preview.ID, wanted.image, wanted.configuration, wanted.environment, wanted.secrets)
}

// DeployBuilt deploys the revision of a build. Errors for the user are a *Refusal.
func DeployBuilt(ctx context.Context, s *apiwrite.Service, build *models.NodeBuild, revision int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := queueDeployment(u, s.Crypt, request{workload: build.NodeWorkloadID, revision: &revision, requester: build.RequestedByUserID, pull: "missing", group: buildGroup + build.UUID})
		return err
	})
}

// imageLogin is the registry login that a Node needs for an image: the credential of the application, or the one of the image storage
// of the cluster for an image that Coolify built. The credential of a built application is only for the image that its build also pushes.
func imageLogin(u *apiwrite.Unit, key *crypt.Encrypter, node *models.Node, workload *models.NodeWorkload, image string) (*registrylogins.Secret, error) {
	built := workload.SourceType != "image"
	team, credential := workload.TeamID, workload.RegistryCredentialID
	if built {
		if nodeimage.Local(image) || node.NodeClusterID == nil {
			return nil, nil
		}
		cluster, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", *node.NodeClusterID)
		if err != nil || cluster == nil {
			return nil, err
		}
		team, credential = cluster.TeamID, cluster.ImageRegistryCredentialID
	}
	login, err := registrylogins.ForImage(u.Ctx, key, team, credential, image)
	refusal, ok := errors.AsType[registrylogins.Refusal](err)
	switch {
	case !ok:
		return login, err
	case built:
		return nil, nil // The storage changed after the build. The server can have the image, or else its pull tells the reason.
	}
	return nil, refuse("%s", string(refusal))
}
