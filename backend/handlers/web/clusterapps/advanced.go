package clusterapps

import (
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodebuild"
	"app/internal/webauth"
	"app/models"
)

func (p *page) advanced() (inertia.Props, error) {
	if !nodebuild.UsesGit(p.workload.SourceType) {
		return nil, webauth.NotFound
	}
	w := p.workload
	return inertia.P(
		"deployment", inertia.P(
			"isAutoDeployEnabled", w.IsAutoDeployEnabled,
			"isAutoCancelQueuedDeploymentsEnabled", w.IsAutoCancelQueuedDeploymentsEnabled,
			"isAutoCancelBuildingDeploymentsEnabled", w.IsAutoCancelBuildingDeploymentsEnabled,
		),
		"gitOptions", inertia.P(
			"isGitSubmodulesEnabled", w.IsGitSubmodulesEnabled,
			"isGitLfsEnabled", w.IsGitLfsEnabled,
			"isGitShallowCloneEnabled", w.IsGitShallowCloneEnabled,
		),
		"urls", inertia.P(
			"deployment", p.link("project.cluster-application.advanced.deployment"),
			"gitOptions", p.link("project.cluster-application.advanced.git-options"),
		),
	), nil
}

var SaveDeploymentSettings = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	if !nodebuild.UsesGit(p.workload.SourceType) || p.stack != nil {
		return nil, webauth.NotFound
	}
	in := p.Form()
	if errs := in.Validate(nil,
		apiwrite.F("isAutoDeployEnabled", "required|boolean"),
		apiwrite.F("isAutoCancelQueuedDeploymentsEnabled", "required|boolean"),
		apiwrite.F("isAutoCancelBuildingDeploymentsEnabled", "required|boolean"),
	); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if err := nodebuild.SaveDeploymentSettings(p.unit, p.workload, nodebuild.DeploymentSettings{
		AutoDeploy:     in.Boolean("isAutoDeployEnabled", false),
		CancelQueued:   in.Boolean("isAutoCancelQueuedDeploymentsEnabled", false),
		CancelBuilding: in.Boolean("isAutoCancelBuildingDeploymentsEnabled", false),
	}); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Deployment settings updated.")
})

var SaveGitOptions = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	if !nodebuild.UsesGit(p.workload.SourceType) || p.stack != nil {
		return nil, webauth.NotFound
	}
	in := p.Form()
	if errs := in.Validate(nil,
		apiwrite.F("isGitSubmodulesEnabled", "required|boolean"),
		apiwrite.F("isGitLfsEnabled", "required|boolean"),
		apiwrite.F("isGitShallowCloneEnabled", "required|boolean"),
	); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if err := models.Update(p.unit.Ctx, p.workload, apiwrite.M(
		"is_git_submodules_enabled", in.Boolean("isGitSubmodulesEnabled", false),
		"is_git_lfs_enabled", in.Boolean("isGitLfsEnabled", false),
		"is_git_shallow_clone_enabled", in.Boolean("isGitShallowCloneEnabled", false),
	)); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Git settings saved. The next build uses them.")
})
