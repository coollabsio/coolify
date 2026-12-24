package deploy

import (
	"regexp"
	"strings"

	"app/internal/compose/php"
	"app/internal/deployqueue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

// containers is getCurrentApplicationContainerStatus() for this application or its preview on a server.
func (d *deployment) containers(on *host) []stopping.Container {
	server, err := serverstate.Load(d.ctx, d.DB, on.ID)
	d.check(err)
	found, err := stopping.Deps{Env: d.env}.ApplicationContainers(d.ctx, &stopping.Server{Server: server}, d.application.UUID(), d.pullRequest, false)
	d.check(err)
	return found
}

var composeService = regexp.MustCompile(`(?:^|,)com\.docker\.compose\.service=([^,]*)`)

// commandContainer finds the container for a deployment command. Several containers need a name in the settings.
func (d *deployment) commandContainer(containers []stopping.Container, wanted, kind string) *stopping.Container {
	seen := map[string]bool{}
	var one []stopping.Container // The first container of each Compose service.
	for _, container := range containers {
		service := container.Names
		if match := composeService.FindStringSubmatch(container.Labels); match != nil {
			service = match[1]
		}
		if !seen[service] {
			seen[service] = true
			one = append(one, container)
		}
	}
	if len(one) == 1 {
		return &one[0]
	}
	names := make([]string, len(one))
	for i, container := range one {
		names[i] = container.Names
	}
	available := strings.Join(names, ", ")
	if !php.Truthy(wanted) {
		d.line("%s", kind+" command: Multiple containers found but no container name specified. Available: "+available)
		return nil
	}
	uuid := d.application.UUID()
	replica := regexp.MustCompile("^" + regexp.QuoteMeta(uuid+"-"+wanted+"-") + `\d+$`)
	for i, container := range one {
		if strings.HasPrefix(container.Names, wanted+"-"+uuid) || replica.MatchString(container.Names) {
			return &one[i]
		}
	}
	d.line("%s", kind+" command: Container '"+wanted+"' not found. Available: "+available)
	return nil
}

var oneLine = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

// inContainer runs a command of the user in a container of the application. The command is any shell text: who can edit
// the application can run commands in its containers. The quotes only keep it inside of sh -c.
func (d *deployment) inContainer(containers []stopping.Container, text, wanted, kind string) command {
	container := d.commandContainer(containers, wanted, kind)
	if container == nil {
		throw(failure("%s command: Could not find a valid container. Is the container name correct?", kind))
	}
	if php.Truthy(container.Names) {
		validateContainerName(container.Names)
	}
	return command{text: "docker exec " + container.Names + " sh -c " + remote.Quote(oneLine.Replace(text)), hidden: true, sensitive: true}
}

// preDeploymentCommand runs in the running container on the deployment server, also when a build server builds.
func (d *deployment) preDeploymentCommand() {
	text := d.application.Text("pre_deployment_command")
	if !php.Truthy(text) {
		return
	}
	before := d.server
	d.server = d.mainServer
	defer func() { d.server = before }()
	containers := d.containers(d.server)
	if len(containers) == 0 {
		d.line("Pre-deployment command: No running containers found. Skipping.")
		return
	}
	d.line("Executing pre-deployment command (see debug log for output/errors).")
	d.run(d.inContainer(containers, text, d.application.Text("pre_deployment_command_container"), "Pre-deployment"))
}

func (d *deployment) postDeploymentCommand() {
	text := d.application.Text("post_deployment_command")
	if !php.Truthy(text) {
		return
	}
	d.line("----------------------------------------")
	d.line("Executing post-deployment command (see debug log for output).")
	containers := d.containers(d.server)
	if len(containers) == 0 {
		d.line("Post-deployment command: No running containers found. Skipping.")
		return
	}
	exec := d.inContainer(containers, text, d.application.Text("post_deployment_command_container"), "Post-deployment")
	exec.save = "post-deployment-command-output"
	if attempt(func() { d.run(exec) }) == nil {
		return
	}
	if output := d.saved[exec.save]; php.Truthy(output) {
		d.line("Post-deployment command failed.")
		d.entry(deployqueue.Entry{Text: output, Error: true, Sensitive: true})
	}
}
