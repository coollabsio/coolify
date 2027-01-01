package clusterapplications

import (
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/gitevents"
	"app/internal/nodebuild"
	"app/internal/nodefailover"
	"app/internal/noderuntime"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
)

var updateFields = []string{
	"name", "description", "internal_dns_name", "docker_registry_image_name", "docker_registry_image_tag",
	"registry_credential_uuid", "start_command", "is_auto_deploy_enabled", "is_auto_cancel_queued_deployments_enabled",
	"is_auto_cancel_building_deployments_enabled", "custom_docker_run_options", "custom_labels", "is_gpu_enabled",
	"gpu_count", "gpu_device_ids", "pre_deployment_command", "post_deployment_command", "deployment_command_timeout",
	"watch_paths", "is_git_submodules_enabled", "is_git_lfs_enabled", "is_git_shallow_clone_enabled", "replicas",
	"selected_server_uuids", "git_repository", "git_commit_sha", "git_source", "git_source_uuid", "git_ssh_known_hosts", "git_branch", "build_pack",
	"base_directory", "dockerfile_location", "publish_directory", "dockerfile", "manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea",
}

var (
	gitFields     = []string{"git_repository", "git_commit_sha", "git_source", "git_source_uuid", "git_ssh_known_hosts"}
	buildFields   = []string{"build_pack", "base_directory", "dockerfile_location", "publish_directory", "dockerfile"}
	imageFields   = []string{"docker_registry_image_name", "docker_registry_image_tag", "registry_credential_uuid", "start_command"}
	webhookFields = []string{"manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea"}
)

func hasAny(in apiwrite.Input, fields []string) bool {
	for _, field := range fields {
		if in.Has(field) {
			return true
		}
	}
	return false
}

// updateGitSource saves the repository, the branch, the commit and the Git source. It reads the repository, so it ends the transaction
// of the request first.
func updateGitSource(c *apiwrite.Call, in apiwrite.Input, found *models.NodeWorkload) error {
	if !nodebuild.UsesGit(found.SourceType) {
		return apiwrite.FailMessage(422, "This application has no Git repository. Create a Git application instead.")
	}
	old := func(field string, stored *string) string {
		if in.Has(field) {
			return in.Text(field)
		}
		return phpvalue.OrEmpty(stored)
	}
	wanted := nodebuild.GitSource{Repository: old("git_repository", found.GitRepository), Branch: old("git_branch", found.GitBranch),
		Commit: old("git_commit_sha", found.GitCommitSha), HostKeys: old("git_ssh_known_hosts", found.GitSSHKnownHosts), Source: nodebuild.SourceOf(found)}
	if kind := in.Text("git_source"); kind == "public" {
		wanted.Source = nodebuild.Source{}
	} else if kind != "" {
		source, _, ok, err := nodebuild.FindSource(c.Ctx, found.TeamID, kind, "uuid", in.Text("git_source_uuid"))
		if err != nil {
			return err
		}
		if !ok {
			errs := apiwrite.NewErrors()
			errs.Add("git_source_uuid", "No source of this kind with this UUID is available to the team.")
			return apiwrite.Invalid(errs)
		}
		wanted.Source = source
	}
	c.SlowReply(slowTime)
	if err := c.Commit(); err != nil {
		return err
	}
	return actionError(nodebuild.SaveGitSource(c.Ctx, c.Acting(), found, wanted, c.P.Allows("write", "", "", "")))
}

// updateBuild saves the settings of the next build.
func updateBuild(c *apiwrite.Call, in apiwrite.Input, found *models.NodeWorkload) error {
	wanted, err := nodebuild.ReadSettings(c.Unit, found)
	if err != nil {
		return err
	}
	for field, value := range map[string]*string{"build_pack": &wanted.BuildPack, "base_directory": &wanted.BaseDirectory, "dockerfile_location": &wanted.DockerfileLocation,
		"publish_directory": &wanted.PublishDirectory, "docker_registry_image_name": &wanted.PushImage, "docker_registry_image_tag": &wanted.PushTag,
		"registry_credential_uuid": &wanted.RegistryCredentialUUID, "start_command": &wanted.StartCommand} {
		if in.Has(field) {
			*value = in.Text(field)
		}
	}
	if in.Has("dockerfile") {
		wanted.Dockerfile = dockerfileOf(in)
	}
	return actionError(nodebuild.SaveSettings(c.Unit, found.ID, wanted, c.P.Allows("write", "", "", "")))
}

// Update changes the settings of a cluster application.
func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	built := nodebuild.Builds(found)
	if hasAny(in, webhookFields) && !built {
		return nil, apiwrite.FailMessage(422, "This application has no webhook secrets.")
	}
	if hasAny(in, gitFields) && !nodebuild.UsesGit(found.SourceType) {
		return nil, apiwrite.FailMessage(422, "This application has no Git repository. Create a Git application instead.")
	}
	if !built && (hasAny(in, buildFields) || in.Has("git_branch")) {
		return nil, apiwrite.FailMessage(422, "This application runs a Docker image. It has no Git or Dockerfile settings.")
	}
	rules := []apiwrite.FieldRules{
		apiwrite.F("name", "string"), apiwrite.F("description", "string|nullable"), apiwrite.F("internal_dns_name", "string"),
		apiwrite.F("docker_registry_image_name", "string|nullable"), apiwrite.F("docker_registry_image_tag", "string|nullable"),
		apiwrite.F("start_command", "string|nullable"), apiwrite.F("registry_credential_uuid", "string|nullable"),
		apiwrite.F("is_auto_deploy_enabled", "boolean"), apiwrite.F("is_auto_cancel_queued_deployments_enabled", "boolean"),
		apiwrite.F("is_auto_cancel_building_deployments_enabled", "boolean"),
		apiwrite.F("watch_paths", "string|nullable"), apiwrite.F("is_git_submodules_enabled", "boolean"),
		apiwrite.F("is_git_lfs_enabled", "boolean"), apiwrite.F("is_git_shallow_clone_enabled", "boolean"),
		apiwrite.F("git_source", "in:public,github-app,gitlab-app,gitea-app,deploy-key"), apiwrite.F("git_source_uuid", "string|nullable"),
		apiwrite.F("replicas", "integer|min:1|max:50"), apiwrite.F("selected_server_uuids", "array"), apiwrite.F("selected_server_uuids.*", "string"),
	}
	for _, field := range append([]string{"git_repository", "git_branch", "build_pack", "dockerfile"}, "git_commit_sha", "git_ssh_known_hosts", "base_directory", "dockerfile_location", "publish_directory") {
		rules = append(rules, apiwrite.F(field, "string|nullable"))
	}
	var webhookRecord *apiwrite.Record
	if hasAny(in, webhookFields) {
		if webhookRecord, err = models.Record(c.Ctx, found); err != nil {
			return nil, err
		}
		for _, field := range webhookFields {
			rules = append(rules, apiwrite.F(field, "nullable|string", apiwrite.ManualWebhookSecret(webhookRecord.Get(field))))
		}
	}
	allowed := updateFields
	if nodefailover.Enabled {
		allowed = append(slices.Clone(updateFields), "is_failover_enabled")
		rules = append(rules, apiwrite.F("is_failover_enabled", "boolean"))
	}
	if err := validate(in, allowed, rules...); err != nil {
		return nil, err
	}
	if hasAny(in, []string{"replicas", "selected_server_uuids"}) && !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, "Missing required permissions: deploy")
	}
	if hasAny(in, gitFields) || in.Has("git_branch") {
		if err := updateGitSource(c, in, found); err != nil {
			return nil, err
		}
	}
	if webhookRecord != nil {
		for _, field := range webhookFields {
			if in.Has(field) {
				if err := webhookRecord.Set(field, in.Get(field)); err != nil {
					return nil, err
				}
			}
		}
		if err := webhookRecord.Unit().Save(webhookRecord); err != nil {
			return nil, err
		}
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
	if built && (hasAny(in, imageFields) || hasAny(in, buildFields)) {
		if err := updateBuild(c, in, found); err != nil {
			return nil, err
		}
	}
	if !built && hasAny(in, imageFields) {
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
	gitOptions := []string{"is_git_submodules_enabled", "is_git_lfs_enabled", "is_git_shallow_clone_enabled"}
	if hasAny(in, gitOptions) {
		if !nodebuild.UsesGit(found.SourceType) {
			errs := apiwrite.NewErrors()
			errs.Add(gitOptions[0], "This application has no Git repository.")
			return nil, apiwrite.Invalid(errs)
		}
		changes := apiwrite.M()
		for _, field := range gitOptions {
			if in.Has(field) {
				changes.Set(field, in.Boolean(field, false))
			}
		}
		if err := models.Update(c.Ctx, found, changes); err != nil {
			return nil, err
		}
	}
	if in.Has("watch_paths") {
		if errs := in.Validate(nil, apiwrite.F("watch_paths", "nullable|string|max:65535")); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		if !nodebuild.UsesGit(found.SourceType) {
			errs := apiwrite.NewErrors()
			errs.Add("watch_paths", "Only a Git application has watch paths.")
			return nil, apiwrite.Invalid(errs)
		}
		normalized := gitevents.NormalizeWatchPaths(in.Text("watch_paths"))
		if err := models.Update(c.Ctx, found, apiwrite.M("watch_paths", phpvalue.OrNil(normalized))); err != nil {
			return nil, err
		}
	}
	if nodefailover.Enabled && in.Has("is_failover_enabled") {
		if found.DatabaseType != nil || found.PreviewOfID != nil || found.NodeStackID != nil {
			return nil, apiwrite.InvalidField("is_failover_enabled", "Only a cluster application or stack has this setting. A stack service uses the setting of its stack.")
		}
		if err := models.Update(c.Ctx, found, apiwrite.M("is_failover_enabled", in.Boolean("is_failover_enabled", false))); err != nil {
			return nil, err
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
		if err := nodebuild.SaveDeploymentSettings(c.Unit, found, nodebuild.DeploymentSettings{
			AutoDeploy: autoDeploy, CancelQueued: autoCancelQueued, CancelBuilding: autoCancelBuilding,
		}); err != nil {
			return nil, err
		}
	}
	if hasAny(in, noderuntime.Fields) {
		values := apiwrite.M()
		for _, field := range noderuntime.Fields {
			if in.Has(field) {
				values.Set(field, in.Get(field))
			}
		}
		if _, err := noderuntime.Update(c.Unit, found, values, &c.P.UserID); err != nil {
			if invalid, ok := errors.AsType[*noderuntime.Invalid](err); ok {
				return nil, apiwrite.Invalid(invalid.Errors)
			}
			return nil, err
		}
	}
	// This starts deployments in transactions of its own, so it is the last change.
	if _, err := ApplyApplicationReplicas(c, in, found); err != nil {
		return nil, err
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
