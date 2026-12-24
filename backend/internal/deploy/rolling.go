package deploy

// rollingState holds the fields that only this part of the job uses.
type rollingState struct{}

// onlyPHP is the reason why PHP must run this deployment, "" when Go can. It runs before the first change.
func (d *deployment) onlyPHP() string { panic("not ported") }

// replicas is replicas().
func (d *deployment) replicas() int64 { panic("not ported") }

// newContainerNames is newContainerNames().
func (d *deployment) newContainerNames() []string { panic("not ported") }

// replicaServiceName is replicaServiceName().
func (d *deployment) replicaServiceName() string { panic("not ported") }

// rollingUpdate is rolling_update().
func (d *deployment) rollingUpdate() { panic("not ported") }

// markNewVersionHealthy is markNewVersionHealthy().
func (d *deployment) markNewVersionHealthy(healthy bool) { panic("not ported") }

// newVersionHealthy is newVersionIsHealthy().
func (d *deployment) newVersionHealthy() bool { panic("not ported") }

// stopHelper is graceful_shutdown_container(skipRemove: true).
func (d *deployment) stopHelper(container string) { panic("not ported") }

// removeContainer is removeContainerWithTimeout().
func (d *deployment) removeContainer(name string) { panic("not ported") }

// stopRunningContainer is stop_running_container().
func (d *deployment) stopRunningContainer(force, immediately bool) { panic("not ported") }

// forgetStaleImageOverrides is DeploymentImageScan::forgetStaleComposeImageOverrides().
func (d *deployment) forgetStaleImageOverrides() { panic("not ported") }

// rememberDockerfileBaseImage is DeploymentImageScan::rememberDockerfileBaseImage().
func (d *deployment) rememberDockerfileBaseImage() { panic("not ported") }

// linkReusedScans is DeploymentImageScan::linkReusedScans().
func (d *deployment) linkReusedScans() { panic("not ported") }

// dispatchScanAfterStart is DeploymentImageScan::dispatchScanAfterStart().
func (d *deployment) dispatchScanAfterStart() { panic("not ported") }

// refreshSecurity is DeploymentImageScan::refreshSecurity().
func (d *deployment) refreshSecurity() { panic("not ported") }

// syncMaintenancePage is Application::syncMaintenancePage().
func (d *deployment) syncMaintenancePage() { panic("not ported") }
