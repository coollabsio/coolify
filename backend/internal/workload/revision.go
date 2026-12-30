package workload

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/config"
	"app/models"
	"go.laravel.com/crypt"
)

const workloadClass = `App\Models\NodeWorkload`

// The settings that a deployment has here. A revision with another one needs a part that does not exist yet.
var knownSettings = []string{"command", "restart_policy", "resources"}

func createRevision(ctx context.Context, workload int64, image string, configuration, environment *apiwrite.Map) (*models.NodeWorkloadRevision, error) {
	hash, err := configurationHash(image, configuration, environment)
	if err != nil {
		return nil, err
	}
	return models.Create[models.NodeWorkloadRevision](ctx, apiwrite.M("node_workload_id", workload, "configuration_hash", hash, "image", image,
		"configuration", configuration, "environment", environment, "secrets", nil, "file_contents", nil))
}

func configurationHash(image string, configuration, environment *apiwrite.Map) (string, error) {
	raw, err := apiwrite.Encode(apiwrite.M("image", image, "configuration", configuration, "environment", environment))
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(config.Get().App.Key))
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// currentRevision is the revision for a new deployment: the latest one, or a new one when the variables of Coolify changed, for
// example after the application got another name. The caller holds the lock of the workload.
func currentRevision(ctx context.Context, key *crypt.Encrypter, workload *models.NodeWorkload) (*models.NodeWorkloadRevision, error) {
	latest, err := latestRevision(ctx, workload.ID)
	if err != nil {
		return nil, err
	}
	if latest == nil || text(latest.Image) == "" {
		return nil, refuse("The application has no image to deploy.")
	}
	configuration, err := openMap(key, &latest.Configuration)
	if err != nil {
		return nil, err
	}
	environment, err := coolifyVariables(ctx, workload)
	if err != nil {
		return nil, err
	}
	hash, err := configurationHash(*latest.Image, configuration, environment)
	if err != nil || hash == latest.ConfigurationHash {
		return latest, err
	}
	return createRevision(ctx, workload.ID, *latest.Image, configuration, environment)
}

func coolifyVariables(ctx context.Context, workload *models.NodeWorkload) (*apiwrite.Map, error) {
	variables := apiwrite.M()
	if !workload.IncludeCoolifyDefaultVariables {
		return variables, nil
	}
	project, environment, err := location(ctx, workload)
	if err != nil {
		return nil, err
	}
	variables.Set("COOLIFY_APP_NAME", workload.Name)
	if environment != nil {
		variables.Set("COOLIFY_ENVIRONMENT_NAME", environment.Name)
	}
	if project != nil {
		variables.Set("COOLIFY_PROJECT_NAME", project.Name)
	}
	return variables, nil
}

func location(ctx context.Context, workload *models.NodeWorkload) (project *models.Project, environment *models.Environment, err error) {
	if workload.ProjectID != nil {
		if project, err = models.First[models.Project](ctx, "", "id=$1", *workload.ProjectID); err != nil {
			return nil, nil, err
		}
	}
	if workload.EnvironmentID != nil {
		environment, err = models.First[models.Environment](ctx, "", "id=$1", *workload.EnvironmentID)
	}
	return project, environment, err
}

// unsupported refuses a workload with a setting that a deployment from here would leave out.
func unsupported(ctx context.Context, key *crypt.Encrypter, workload *models.NodeWorkload) error {
	var found []string
	add := func(name string, has bool) {
		if has {
			found = append(found, name)
		}
	}
	mounts, err := openMap(key, workload.FileMounts)
	if err != nil {
		return err
	}
	add("a stack", workload.NodeStackID != nil)
	add("a database", text(workload.DatabaseType) != "")
	add("a preview deployment", workload.PreviewOfID != nil)
	add("a build from source", workload.SourceType != "image")
	add("a private registry", workload.RegistryCredentialID != nil)
	add("custom Docker options", text(workload.CustomDockerRunOptions) != "")
	add("custom labels", text(workload.CustomLabels) != "")
	add("a GPU", workload.IsGPUEnabled)
	add("a health check", workload.HealthCheckEnabled)
	add("file mounts", mounts.Len() > 0)
	add("deployment commands", text(workload.PreDeploymentCommand) != "" || text(workload.PostDeploymentCommand) != "")
	variables, err := models.Exists[models.EnvironmentVariable](ctx, "resourceable_type=$1 AND resourceable_id=$2 AND NOT is_preview", workloadClass, workload.ID)
	if err != nil {
		return err
	}
	add("environment variables", variables)
	ports, err := models.Exists[models.NodePublishedPort](ctx, "node_workload_id=$1", workload.ID)
	if err != nil {
		return err
	}
	add("published ports", ports)
	volumes, err := models.Exists[models.NodeVolume](ctx, "node_workload_id=$1 AND detached_at IS NULL", workload.ID)
	if err != nil {
		return err
	}
	add("volumes", volumes)

	if len(found) == 0 {
		latest, err := latestRevision(ctx, workload.ID)
		if err != nil {
			return err
		}
		if latest != nil {
			configuration, err := openMap(key, &latest.Configuration)
			if err != nil {
				return err
			}
			for _, setting := range configuration.Keys() {
				add("the setting "+clusternode.Limit(setting, 100), !slices.Contains(knownSettings, setting))
			}
		}
	}
	if len(found) > 0 {
		return refuse("The application uses %s. This version of Coolify cannot deploy that to a cluster yet.", strings.Join(found, ", "))
	}
	return nil
}
