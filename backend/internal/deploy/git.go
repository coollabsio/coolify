package deploy

// gitState holds the fields that only this part of the job uses.
type gitState struct{}

// gitURL is the customRepository() of the application (convertGitUrl()).
func (d *deployment) gitURL() (repository, port string) { panic("not ported") }

// deployStaticArchive is deploy_static_archive().
func (d *deployment) deployStaticArchive() { panic("not ported") }

// writeConfigurations is write_deployment_configurations().
func (d *deployment) writeConfigurations(initializeStorage bool) { panic("not ported") }

// createWorkdir is create_workdir().
func (d *deployment) createWorkdir() { panic("not ported") }

// prepareBuilder is prepare_builder_image().
func (d *deployment) prepareBuilder(first bool) { panic("not ported") }

// checkGit is check_git_if_build_needed().
func (d *deployment) checkGit() { panic("not ported") }

// cloneRepository is clone_repository().
func (d *deployment) cloneRepository() { panic("not ported") }

// syncPreservedStorageTypes is syncPreservedStorageTypesWithRepository().
func (d *deployment) syncPreservedStorageTypes() { panic("not ported") }

// cleanupGit is cleanup_git().
func (d *deployment) cleanupGit() { panic("not ported") }
