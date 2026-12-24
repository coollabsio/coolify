package deploy

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/dockerconf"
	"app/internal/remote"
	"app/internal/stopping"
)

const (
	dashes           = "----------------------------------------"
	defaultDrainTime = 5   // DEFAULT_ROLLING_UPDATE_DRAIN_SECONDS
	maxDrainTime     = 300 // MAX_ROLLING_UPDATE_DRAIN_SECONDS
)

// rollingState holds the fields that only this part of the job uses.
type rollingState struct {
	replicaCount int64  // replicas, 0 until it is read.
	baseImage    string // DeploymentImageScan::$baseImageRef, "" is null.
}

// replicas is replicas().
func (d *deployment) replicas() int64 {
	if d.replicaCount != 0 {
		return d.replicaCount
	}
	d.replicaCount = 1
	if wanted := apiwrite.Int(d.application.Get("replicas")); wanted > 1 && d.pullRequest == 0 {
		var reason string
		d.tx(func(u *apiwrite.Unit) error {
			app, err := application.Open(u, d.application)
			if err == nil {
				reason, err = app.ReplicasUnavailable()
			}
			return err
		})
		if reason == "" {
			d.replicaCount = wanted
		}
	}
	return d.replicaCount
}

// newContainerNames is newContainerNames().
func (d *deployment) newContainerNames() []string {
	if d.replicas() == 1 {
		return []string{d.containerName}
	}
	var names []string
	for number := int64(1); number <= d.replicas(); number++ {
		names = append(names, fmt.Sprintf("%s-%s-%d", d.composeProjectName(), d.replicaServiceName(), number))
	}
	return names
}

// replicaServiceName is replicaServiceName().
func (d *deployment) replicaServiceName() string {
	if _, name, found := strings.Cut(d.containerName, d.composeProjectName()+"-"); found {
		return name
	}
	return d.containerName
}

// wrapped is new DeploymentException($message, $e->getCode(), $e).
func wrapped(message string, e *exception) *exception {
	return &exception{class: deploymentException, message: message, code: e.code, previous: e}
}

// rollingUpdate is rolling_update().
func (d *deployment) rollingUpdate() {
	d.ensurePreviewImagesHaveNoReservedLabels()
	d.applyStartPin()
	d.checkGate(d.productionImageName)
	thrown := attempt(func() {
		d.startDeployPhase()
		d.writeComposeFileToWorkdir()
		if d.server.swarm() {
			d.line("Rolling update started.")
			d.run(command{text: d.inHelper("docker stack deploy --detach=true --with-registry-auth -c " + d.workdir + d.composeLocation + " " + d.application.UUID())})
			d.line("Rolling update completed.")
			return
		}
		if d.useBuildServer {
			d.writeConfigurations(false)
			d.server = d.mainServer
		}
		consistent := yes(d.setting, "is_consistent_container_name_enabled")
		ports := d.application.Raw("ports_mappings") != nil
		address := strings.Contains(d.application.Text("custom_docker_run_options"), "--ip")
		if ports || consistent || d.pullRequest != 0 || address {
			d.line(dashes)
			if ports {
				d.line("Application has ports mapped to the host system, rolling update is not supported.")
			}
			if consistent {
				d.line("Consistent container name feature enabled, rolling update is not supported.")
			}
			if consistent && filled(d.setting.Text("custom_internal_name")) {
				d.line("Custom internal name is set, rolling update is not supported.")
			}
			if d.pullRequest != 0 {
				d.setting.SetRaw("is_consistent_container_name_enabled", true)
				d.line("Pull request deployment, rolling update is not supported.")
			}
			if address {
				d.line("Custom IP address is set, rolling update is not supported.")
			}
			d.stopRunningContainer(true, false)
			d.startByComposeFile()
			return
		}
		d.line(dashes)
		d.line("Rolling update started.")
		d.containersBefore = []string{}
		for _, container := range d.containers(d.server) {
			d.containersBefore = append(d.containersBefore, container.Names)
		}
		d.startByComposeFile()
		d.healthCheck()
		d.stopRunningContainer(false, d.waitForProxy())
		d.line("Rolling update completed.")
	})
	if thrown == nil {
		return
	}
	if thrown.logged {
		throw(thrown)
	}
	throw(wrapped("Rolling update failed ("+thrown.class+"): "+thrown.message, thrown))
}

// waitForProxy is wait_for_proxy_to_route_new_container(). The proxy adds the new container some seconds after it is
// healthy, so the old containers must run until then. It returns true when they must stop at once: Traefik drops a
// router that two containers define differently until the old container exits.
func (d *deployment) waitForProxy() bool {
	if !d.newVersionHealthy() {
		return false
	}
	names := []string{d.newContainerNames()[0]}
	for _, container := range d.containers(d.server) {
		if container.State == "running" && !slices.Contains(d.newContainerNames(), container.Names) {
			names = append(names, container.Names)
		}
	}
	if len(names) == 1 {
		return false
	}
	output := d.instantWith(d.server, remote.Opts{IgnoreErrors: true}, "docker inspect --format '{{json .Config.Labels}}' "+stopping.QuoteAll(names))
	labels := proxyLabels(output.Text)
	if slices.ContainsFunc(labels, func(other containerLabels) bool { return other.text != labels[0].text }) {
		if labels[0].retry && !slices.ContainsFunc(labels[1:], func(old containerLabels) bool { return old.retry }) {
			d.line("The proxy labels changed to retry failed connections, so the old containers stop now, without waiting and without the grace period.")
			return true
		}
		d.line("The proxy labels changed, so the old containers stop without waiting.")
		return false
	}
	seconds := int64(defaultDrainTime)
	if value := d.setting.Get("rolling_update_drain_seconds"); value != nil {
		seconds = min(max(apiwrite.Int(value), 0), maxDrainTime)
	}
	if seconds == 0 {
		return false
	}
	target := "new container"
	if d.replicas() > 1 {
		target = "new replicas"
	}
	d.line("Waiting %d seconds for the proxy to send traffic to the %s.", seconds, target)
	d.sleep(seconds)
	return false
}

type containerLabels struct {
	text  string // The sorted labels as JSON.
	retry bool   // Traefik tries another container when a connection fails.
}

// proxyLabels reads one JSON object of labels from each line, and keeps the labels of the proxies.
func proxyLabels(output string) []containerLabels {
	var all []containerLabels
	for line := range strings.SplitSeq(anyBreak.Replace(trim(output)), "\n") {
		labels, _ := php.DecodeJSON(line).(*php.Array)
		kept := map[string]string{}
		var one containerLabels
		if labels != nil {
			for _, key := range labels.StringKeys() {
				if !strings.HasPrefix(key, "traefik.") && !strings.HasPrefix(key, "caddy") {
					continue
				}
				kept[key] = php.String(labels.Get(key))
				if strings.HasPrefix(key, "traefik.http.middlewares.retry-") && strings.HasSuffix(key, ".retry.attempts") {
					one.retry = true
				}
			}
		}
		text, _ := json.Marshal(kept)
		one.text = string(text)
		all = append(all, one)
	}
	return all
}

// anyBreak finds what \R matches in bytes. PHP also breaks a UTF-8 letter that contains the byte 0x85.
var anyBreak = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\x85", "\n")

// startByComposeFile is start_by_compose_file(). Docker creates a missing bind source as an empty directory, so the
// content files are written first.
func (d *deployment) startByComposeFile() {
	d.writeMissingContentFiles("", "", "")
	up := func(prefix, directory, options string) string {
		return prefix + d.coolifyVariables + " docker compose --project-name " + d.composeProjectName() + " --project-directory " + directory + options + "--build -d"
	}
	if e := attempt(func() {
		d.run(command{text: "touch " + d.configurationDir + "/.env", hidden: true},
			command{text: remote.NetworkConnectCommand(d.destination.Text("network")), hidden: true, ignoreErrors: true})
		switch {
		case d.buildPack == "dockerimage":
			if d.pinnedImage == "" && !d.startPinned {
				d.pullDockerImage()
			}
			d.run(command{text: d.inHelper(up("", d.workdir, " up ")), hidden: true})
		case d.useBuildServer:
			// A digest cannot change in the registry, so Compose pulls it only when it is missing.
			pull := "--pull always "
			if d.pinnedImage != "" {
				pull = ""
			}
			d.run(command{text: up(dockerconf.DockerConfigPrefix(d.server.Server), d.configurationDir, " -f "+d.configurationDir+d.composeLocation+" up "+pull), hidden: true})
		default:
			d.run(command{text: d.inHelper(up("", d.workdir, " -f "+d.workdir+d.composeLocation+" up ")), hidden: true})
		}
		if d.replicas() > 1 {
			d.line("%d new replicas started.", d.replicas())
		} else {
			d.line("New container started.")
		}
	}); e != nil {
		throw(wrapped("Failed to start container: "+e.message, e))
	}
}

// pullDockerImage is pull_docker_image(). An image that is only on the server cannot be pulled.
func (d *deployment) pullDockerImage() {
	d.line("Pulling latest images from the registry.")
	thrown := attempt(func() {
		d.run(command{text: d.inHelper("docker compose --project-name " + d.composeProjectName() + " --project-directory " + d.workdir + " pull"), hidden: true})
	})
	if thrown == nil {
		return
	}
	if thrown.class != deploymentException {
		throw(thrown)
	}
	d.run(command{text: d.inHelper("docker image inspect --format " + remote.Quote("{{.Id}}") + " " + remote.Quote(d.productionImageName) + " 2>/dev/null || true"), hidden: true, save: "local_docker_image", replace: true})
	if d.saved["local_docker_image"] == "" {
		throw(thrown)
	}
	d.warn("%s", "Could not pull the image ("+d.productionImageName+") from the registry. Using the image that is already on the server.")
}

// queryLogs is query_logs(). Container logs can hold secrets, so only users who can change the application see them.
func (d *deployment) queryLogs(container string) {
	d.line(dashes)
	d.line("Container logs:")
	d.run(command{text: "timeout -k 5s 30s docker logs -n 100 " + remote.Quote(container), logType: "stderr", ignoreErrors: true, sensitive: true})
	d.line(dashes)
}
