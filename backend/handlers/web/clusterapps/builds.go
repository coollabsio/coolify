package clusterapps

import (
	"fmt"
	"regexp"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodebuild"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// buildLog is the log of a build. A build that was deployed shows its deployment too.
func (p *page) buildLog(uuid string) (inertia.Props, bool, error) {
	build, err := p.build(uuid)
	if err != nil {
		return nil, false, err
	}
	if build.NodeWorkloadRevisionID != nil {
		operation, err := models.First[models.NodeOperation](p.unit.Ctx, "id DESC",
			"node_workload_id=$1 AND command_type='workload.deploy.v1' AND node_workload_revision_id=$2", p.workload.ID, *build.NodeWorkloadRevisionID)
		if err != nil {
			return nil, false, err
		}
		if operation != nil {
			props, err := p.deployment(operation)
			return props, active(operation.Status), err
		}
	}
	step, err := p.buildStep(build, true)
	if err != nil {
		return nil, false, err
	}
	note := "Nothing was deployed. The application has no server."
	switch build.Status {
	case nodebuild.Queued, nodebuild.Running:
		note = "The deploy starts when the build succeeds."
	case nodebuild.Failed:
		note = "The deploy did not start because the build failed."
	case nodebuild.Cancelled:
		note = "The deploy did not start because the build was cancelled."
	}
	label, badge := clusternode.DeploymentStatus(shownStatus(build))
	return inertia.P("uuid", build.UUID, "build", step, "status", label, "deployStatus", nil, "statusType", badge, "isActive", nodebuild.Active(build),
		"duration", nil, "deployStarted", false, "deployOpen", false, "deployNote", note, "lines", []inertia.Props{}), nodebuild.Active(build), nil
}

func (p *page) build(uuid string) (*models.NodeBuild, error) {
	build, err := models.First[models.NodeBuild](p.unit.Ctx, "", "uuid=$1 AND node_workload_id=$2", uuid, p.workload.ID)
	if err == nil && build == nil {
		err = webauth.Missing("NodeBuild")
	}
	return build, err
}

// buildOf is the build that made the image of a revision, or nil.
func (p *page) buildOf(revision *models.NodeWorkloadRevision) (*models.NodeBuild, error) {
	if revision == nil {
		return nil, nil
	}
	return models.First[models.NodeBuild](p.unit.Ctx, "id DESC", "node_workload_revision_id=$1 AND node_workload_id=$2", revision.ID, p.workload.ID)
}

// shownStatus is the state in the words of statusTexts. A build that runs or waits has the same labels as a deployment.
func shownStatus(build *models.NodeBuild) string {
	switch build.Status {
	case nodebuild.Queued:
		return clusternode.Queued
	case nodebuild.Running:
		return clusternode.Running
	case nodebuild.Succeeded:
		return clusternode.Succeeded
	case nodebuild.Failed:
		return clusternode.Failed
	}
	return clusternode.Cancelled
}

var errorLine = regexp.MustCompile(`^(error: |#\d+ ERROR: | ERRO )`)

func (p *page) buildStep(build *models.NodeBuild, open bool) (inertia.Props, error) {
	stored, err := models.List[models.NodeBuildLogLine](p.unit.Ctx, "id", "node_build_id=$1", build.ID)
	if err != nil {
		return nil, err
	}
	lines := []inertia.Props{}
	for _, line := range stored {
		lines = append(lines, logLine(line.LoggedAt, line.Line, errorLine.MatchString(line.Line)))
	}
	if reason := phpvalue.OrEmpty(build.Error); build.Status == nodebuild.Failed && reason != "" {
		at := moment(build.UpdatedAt)
		if build.FinishedAt != nil {
			at = *build.FinishedAt
		}
		lines = append(lines, logLine(at, "Build failed: "+reason, true))
	}
	var duration any
	if build.StartedAt != nil && build.FinishedAt != nil {
		duration = phptime.Duration(*build.StartedAt, *build.FinishedAt)
	}
	label, badge := clusternode.DeploymentStatus(shownStatus(build))
	return inertia.P("uuid", build.UUID, "status", label, "statusType", badge, "isActive", nodebuild.Active(build), "open", open,
		"duration", duration, "lines", lines), nil
}

func sourceLabel(build *models.NodeBuild) string {
	if branch := phpvalue.OrEmpty(build.GitBranch); branch != "" {
		return branch + " · " + nodebuild.Label(build.SourceType)
	}
	return nodebuild.Label(build.SourceType)
}

func shortCommit(build *models.NodeBuild) any {
	sha := phpvalue.OrEmpty(build.CommitSha)
	return phpvalue.OrNil(sha[:min(8, len(sha))])
}

func (p *page) buildRow(build *models.NodeBuild) (inertia.Props, error) {
	source := "Automatic"
	if build.RequestedByUserID != nil {
		source = "Manual"
	}
	duration := "-"
	switch {
	case build.StartedAt == nil && nodebuild.Active(build):
		position, total, err := nodebuild.Position(p.unit.Ctx, build)
		if err != nil {
			return nil, err
		}
		duration = "Waiting"
		if position > 0 {
			duration = fmt.Sprintf("Waiting %d of %d", position, total)
		}
	case build.StartedAt == nil:
	case nodebuild.Active(build):
		duration = phptime.Duration(*build.StartedAt, p.unit.Now())
	case build.FinishedAt != nil:
		duration = phptime.Duration(*build.StartedAt, *build.FinishedAt)
	}
	created := moment(build.CreatedAt)
	label, badge := clusternode.DeploymentStatus(shownStatus(build))
	return inertia.P("kind", "build", "uuid", build.UUID, "href", p.link(buildRoute, "build_uuid", build.UUID), "status", label, "statusType", badge,
		"source", source, "revision", shortCommit(build), "commitUrl", phpvalue.OrNil(nodebuild.CommitURL(build)), "image", sourceLabel(build),
		"imageTitle", phpvalue.Nullable(build.GitRepository), "createdAt", phptime.DateTime(created), "duration", duration, "node", nil,
		"age", phptime.Short(created, p.unit.Now()), "rollbackDeploymentUuid", nil), nil
}

// CancelBuild cancels a build of the application that waits or runs.
var CancelBuild = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Deploy); err != nil {
		return nil, err
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("build_uuid", "required", "string", "max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	build, err := p.build(in.Text("build_uuid"))
	if err != nil {
		return nil, err
	}
	cancelled, err := nodebuild.CancelIn(p.unit, build.ID)
	if err != nil {
		return nil, err
	}
	if !cancelled {
		return resources.Error(p.Context, "This build already ended.")
	}
	return resources.Toasts(p.Context, inertia.P(), resources.Toast{Type: "success", Title: "Success", Text: "Build cancelled."})
})
