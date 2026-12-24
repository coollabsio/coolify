package deploy

import (
	"app/internal/compose/php"
)

// composeState holds the fields that only this part of the job uses.
type composeState struct{}

// deployCompose is deploy_docker_compose_buildpack().
func (d *deployment) deployCompose() { panic("not ported") }

// composeEnvironmentScopes is compose_environment_scopes().
func (d *deployment) composeEnvironmentScopes() *php.Array { panic("not ported") }

// composeServiceBaseName is compose_service_base_name().
func (d *deployment) composeServiceBaseName(service string) string { panic("not ported") }

// composeProjectName is composeProjectName().
func (d *deployment) composeProjectName() string { panic("not ported") }

// fileStoragePullRequest is previewFileStoragePullRequestId().
func (d *deployment) fileStoragePullRequest() int64 { panic("not ported") }

// writeMissingContentFiles is write_missing_content_files(). "" is null.
func (d *deployment) writeMissingContentFiles(composeFile, projectDirectory, envFile string) {
	panic("not ported")
}

// previewMayComeFromFork is previewMayComeFromFork().
func (d *deployment) previewMayComeFromFork() bool { panic("not ported") }

// ensurePreviewImagesHaveNoReservedLabels is ensurePreviewImagesHaveNoReservedLabels().
func (d *deployment) ensurePreviewImagesHaveNoReservedLabels() { panic("not ported") }

// generateComposeFile is generate_compose_file().
func (d *deployment) generateComposeFile() { panic("not ported") }

// writeComposeFileToWorkdir is write_compose_file_to_workdir().
func (d *deployment) writeComposeFileToWorkdir() { panic("not ported") }
