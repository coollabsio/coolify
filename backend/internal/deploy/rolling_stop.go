package deploy

import (
	"crypto/md5"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"app/internal/compose/php"
	"app/internal/config"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/stopping"
)

// stopCommand uses the grace period of the application, or timeout when it is not nil.
func (d *deployment) stopCommand(container string, timeout *int) command {
	seconds := 1
	if timeout != nil {
		seconds = *timeout
	} else if setting := d.setting.StopGracePeriod; setting != nil {
		seconds = stopping.GracePeriod(*setting)
	} else if !config.Get().Local() {
		seconds = stopping.GracePeriod(0)
	}
	return command{text: stopping.StopCommand(seconds, remote.Quote(container), phpvalue.OrEmpty(d.server.settings.DockerVersion)), hidden: true, ignoreErrors: true}
}

// stopHelper is graceful_shutdown_container(skipRemove: true). A helper container starts with --rm, and it must also
// stop when the deployment was cancelled.
func (d *deployment) stopHelper(container string) {
	stop := d.stopCommand(container, nil)
	stop.always = true
	d.stopped(container, func() { d.run(stop) })
}

// stopContainer is graceful_shutdown_container().
func (d *deployment) stopContainer(container string, timeout *int) {
	d.stopped(container, func() {
		d.run(d.stopCommand(container, timeout))
		d.removeContainer(container)
	})
}

func (d *deployment) stopped(container string, stop func()) {
	if e := attempt(stop); e != nil {
		d.warn("%s", "Error stopping container "+container+": "+e.message)
	}
}

// removeContainer is removeContainerWithTimeout().
func (d *deployment) removeContainer(name string) {
	sum := md5.Sum([]byte(name))
	remove := command{text: stopping.RemoveCommandWithTimeout(name), hidden: true, ignoreErrors: true, save: "container_remove_" + hex.EncodeToString(sum[:]), replace: true}
	d.run(remove)
	if !strings.Contains(d.saved[remove.save], stopping.RemoveTimedOut) {
		return
	}
	d.warn("%s", "Warning: Removing container "+name+" timed out after 60 seconds. The deployment will continue and cleanup will be retried in 5 minutes.")
	d.dispatch(handoff.Job{Class: `App\Jobs\RemoveContainerJob`, Args: handoff.Args{"serverId": d.server.ID, "containerName": name}, Delay: 5 * time.Minute})
}

// stopRunningContainer is stop_running_container(). When the new container is not healthy, the old one keeps running.
func (d *deployment) stopRunningContainer(force, immediately bool) {
	if !force && !d.newVersionHealthy() {
		if !d.healthcheckDisabled() && (php.Truthy(d.application.Text("dockerfile")) || d.buildPack == "dockerfile" || d.buildPack == "dockerimage") {
			d.line(dashes)
			d.line("WARNING: Dockerfile or Docker Image based deployment detected. The healthcheck needs a curl or wget command to check the health of the application. Please make sure that it is available in the image or turn off healthcheck on Coolify's UI.")
			d.line(dashes)
		}
		const message = "New container is not healthy, rolling back to the old container."
		d.line(message)
		// failed() removes the new containers after this.
		for _, name := range d.newContainerNames() {
			d.stopHelper(name)
		}
		throw(loggedFailure(message))
	}
	if e := attempt(func() {
		d.line("Removing old containers.")
		var timeout *int
		if immediately {
			timeout = new(int)
		}
		for _, name := range d.oldContainerNames(d.containers(d.server)) {
			d.stopContainer(name, timeout)
		}
	}); e != nil {
		// The new version is healthy, or the old containers had to stop first, so this is only cleanup.
		d.entry(deployqueue.Entry{Text: "Warning: Could not remove old container: " + e.message, Error: true, Hidden: true})
	}
}

// oldContainerNames is containerNamesToRemove() with a consistent container name, else oldGeneratedContainerNames().
func (d *deployment) oldContainerNames(containers []stopping.Container) (names []string) {
	consistent := d.setting.IsConsistentContainerNameEnabled
	for _, container := range containers {
		name := container.Names
		switch {
		case !php.Truthy(name), consistent && slices.Contains(names, name):
			continue
		case consistent:
		case d.pullRequest == 0 && (name == d.containerName || slices.Contains(d.newContainerNames(), name)):
			continue
		case d.containersBefore != nil && !slices.Contains(d.containersBefore, name):
			continue
		}
		names = append(names, name)
	}
	if consistent && php.Truthy(d.containerName) && !slices.Contains(names, d.containerName) {
		names = append(names, d.containerName)
	}
	return names
}
