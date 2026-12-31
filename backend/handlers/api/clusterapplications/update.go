package clusterapplications

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/workload"
	"app/models"
)

var updateFields = []string{
	"name", "description", "internal_dns_name", "docker_registry_image_name", "docker_registry_image_tag",
	"registry_credential_uuid", "start_command", "is_auto_deploy_enabled", "is_auto_cancel_queued_deployments_enabled",
	"is_auto_cancel_building_deployments_enabled", "custom_docker_run_options", "custom_labels", "is_gpu_enabled",
	"gpu_count", "gpu_device_ids", "pre_deployment_command", "post_deployment_command", "deployment_command_timeout",
	"watch_paths", "is_git_submodules_enabled", "is_git_lfs_enabled", "is_git_shallow_clone_enabled", "replicas",
	"selected_server_uuids", "git_repository", "git_commit_sha", "git_source", "git_source_uuid", "git_branch", "build_pack",
	"base_directory", "dockerfile_location", "publish_directory", "dockerfile",
}

var unsupportedUpdate = []string{
	"custom_docker_run_options", "custom_labels", "is_gpu_enabled", "gpu_count", "gpu_device_ids",
	"pre_deployment_command", "post_deployment_command", "deployment_command_timeout", "watch_paths",
	"is_git_submodules_enabled", "is_git_lfs_enabled", "is_git_shallow_clone_enabled", "replicas", "selected_server_uuids",
	"git_repository", "git_commit_sha", "git_source", "git_source_uuid", "git_branch", "build_pack", "base_directory",
	"dockerfile_location", "publish_directory", "dockerfile",
}

func hasAny(in apiwrite.Input, fields []string) bool {
	for _, field := range fields {
		if in.Has(field) {
			return true
		}
	}
	return false
}

// Update changes the settings of a cluster application from a Docker image.
func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write, isApplication)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if hasAny(in, []string{"git_branch", "build_pack", "base_directory", "dockerfile_location", "publish_directory", "dockerfile"}) {
		return nil, apiwrite.FailMessage(422, "This application runs a Docker image. It has no Git or Dockerfile settings.")
	}
	if hasAny(in, unsupportedUpdate) {
		errs := apiwrite.NewErrors()
		for _, field := range unsupportedUpdate {
			if in.Has(field) {
				errs.Add(field, "This field is not available for cluster applications in this version of Coolify yet.")
			}
		}
		return nil, apiwrite.Invalid(errs)
	}
	rules := []apiwrite.FieldRules{
		apiwrite.F("name", "string"), apiwrite.F("description", "string|nullable"), apiwrite.F("internal_dns_name", "string"),
		apiwrite.F("docker_registry_image_name", "string|nullable"), apiwrite.F("docker_registry_image_tag", "string|nullable"),
		apiwrite.F("start_command", "string|nullable"), apiwrite.F("registry_credential_uuid", "string|nullable"),
		apiwrite.F("is_auto_deploy_enabled", "boolean"), apiwrite.F("is_auto_cancel_queued_deployments_enabled", "boolean"),
		apiwrite.F("is_auto_cancel_building_deployments_enabled", "boolean"),
	}
	if err := validate(in, updateFields, rules...); err != nil {
		return nil, err
	}
	if in.Has("internal_dns_name") {
		if _, err := workload.RenameDNS(c.Unit, found.ID, in.Text("internal_dns_name")); err != nil {
			return nil, actionError(err)
		}
	}
	if in.Has("name") || in.Has("description") {
		check := apiwrite.M()
		rules := []apiwrite.FieldRules{}
		values := apiwrite.M()
		if in.Has("name") {
			check.Set("name", in.Get("name"))
			rules = append(rules, apiwrite.F("name", apiwrite.RulesOf("nameRules()")...))
			values.Set("name", strings.TrimSpace(in.Text("name")))
		}
		if in.Has("description") {
			check.Set("description", in.Get("description"))
			rules = append(rules, apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...))
			description := strings.TrimSpace(in.Text("description"))
			if description == "" {
				values.Set("description", nil)
			} else {
				values.Set("description", description)
			}
		}
		if errs := (apiwrite.Input{Map: check}).Validate(apiwrite.MessagesOf("combinedMessages()"), rules...); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		workloadRow, err := models.Lock[models.NodeWorkload](c.Ctx, found.ID)
		if err != nil {
			return nil, err
		}
		if workloadRow == nil {
			return nil, apiwrite.NotFound("Application")
		}
		if err := models.Update(c.Ctx, workloadRow, values); err != nil {
			return nil, err
		}
	}
	if hasAny(in, []string{"docker_registry_image_name", "docker_registry_image_tag", "registry_credential_uuid", "start_command"}) {
		wanted, err := workload.ReadConfiguration(c.Unit, found.ID)
		if err != nil {
			return nil, err
		}
		if in.Has("docker_registry_image_name") {
			wanted.ImageName = strings.TrimSpace(in.Text("docker_registry_image_name"))
		}
		if in.Has("docker_registry_image_tag") {
			wanted.ImageTag = strings.TrimSpace(in.Text("docker_registry_image_tag"))
		}
		if in.Has("registry_credential_uuid") {
			wanted.RegistryCredentialUUID = in.Text("registry_credential_uuid")
		} else if wanted.RegistryCredentialUUID, err = workload.RegistryCredentialUUID(c.Unit, found); err != nil {
			return nil, err
		}
		errs := (apiwrite.Input{Map: apiwrite.M("docker_registry_image_name", wanted.ImageName, "docker_registry_image_tag", wanted.ImageTag, "start_command", in.Get("start_command"))}).Validate(nil,
			apiwrite.F("docker_registry_image_name", append([]any{"required"}, apiwrite.RulesOf("dockerImageNameRules()")[1:]...)...),
			apiwrite.F("docker_registry_image_tag", apiwrite.RulesOf("dockerImageTagRules()")...),
			apiwrite.F("start_command", "nullable", "string", "max:16384"),
		)
		if in.Has("start_command") {
			if wanted.Command, err = workload.SplitCommand(in.Text("start_command")); err != nil {
				errs.Add("start_command", err.Error())
			}
		}
		if errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		if err := workload.SaveConfiguration(c.Unit, found.ID, wanted, c.P.Allows("write", "", "", "")); err != nil {
			return nil, actionError(err)
		}
	}
	if hasAny(in, []string{"is_auto_deploy_enabled", "is_auto_cancel_queued_deployments_enabled", "is_auto_cancel_building_deployments_enabled"}) {
		autoDeploy := found.IsAutoDeployEnabled
		if in.Has("is_auto_deploy_enabled") {
			autoDeploy = in.Boolean("is_auto_deploy_enabled", autoDeploy)
		}
		autoCancelQueued := found.IsAutoCancelQueuedDeploymentsEnabled
		if in.Has("is_auto_cancel_queued_deployments_enabled") {
			autoCancelQueued = in.Boolean("is_auto_cancel_queued_deployments_enabled", autoCancelQueued)
		}
		autoCancelBuilding := found.IsAutoCancelBuildingDeploymentsEnabled
		if in.Has("is_auto_cancel_building_deployments_enabled") {
			autoCancelBuilding = in.Boolean("is_auto_cancel_building_deployments_enabled", autoCancelBuilding)
		}
		if err := models.Update(c.Ctx, found, apiwrite.M(
			"is_auto_deploy_enabled", autoDeploy,
			"is_auto_cancel_queued_deployments_enabled", autoCancelQueued || autoCancelBuilding,
			"is_auto_cancel_building_deployments_enabled", autoCancelBuilding,
		)); err != nil {
			return nil, err
		}
	}
	refreshed, err := models.First[models.NodeWorkload](c.Ctx, "", "id=$1", found.ID)
	if err != nil {
		return nil, err
	}
	if refreshed == nil {
		return nil, apiwrite.NotFound("Application")
	}
	list, err := present(c, []*models.NodeWorkload{refreshed})
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, list[0])
}
