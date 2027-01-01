package misc

import (
	"cmp"
	"slices"
	"strings"

	"app/internal/config"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/stopping"
)

const runnerSecrets = "/data/coolify/github-runners"

func runnerName(uuid string) string { return "coolify-runner-" + uuid }

// runnerCleanup removes every Docker resource and the secret file of a runner. Missing resources are ignored.
func runnerCleanup(uuid string) []string {
	name := runnerName(uuid)
	return []string{
		"docker rm -f -v " + name + " " + name + "-dind > /dev/null 2>&1 || true",
		"docker volume rm " + name + "-sock " + name + "-work " + name + "-externals > /dev/null 2>&1 || true",
		"docker network rm " + name + " > /dev/null 2>&1 || true",
		"rm -f " + runnerSecrets + "/" + uuid + ".env " + runnerSecrets + "/" + uuid + "-job-started.sh",
	}
}

const runnerList = `timeout -k 5s 20s docker ps -a --filter label=coolify.githubRunner=true --format '{{.Label "coolify.githubRunnerExecution"}} {{.Names}} {{.State}} {{.Label "coolify.githubRunnerServer"}}'`

// pullRequestHook stops the jobs of pull requests before any step runs. GitHub gives a runner any queued job with matching
// labels, so the check must run in the runner. An unknown event fails. The hook ends its parent, the worker process of the
// job. The runner then reports the job as failed with the stderr of the worker, and exits. The runner starts the hook with
// bash -e, so nothing before the kill may fail.
const pullRequestHook = `#!/bin/bash
case "${GITHUB_EVENT_NAME:-}" in
  pull_request|pull_request_target|pull_request_review|pull_request_review_comment|"")
    echo "This Coolify runner does not run pull request jobs. Allow pull request jobs in the GitHub runner settings of the server to run them." 2> /dev/null > "/proc/$PPID/fd/2" || true
    kill -KILL "$PPID"
    exit 1
    ;;
esac
exit 0
`

// runnerConfig is a row of github_runner_configs.
type runnerConfig struct {
	id, server        int64
	labels            []string
	architecture      string
	allowPullRequests bool
	maxRunners        int64
	dockerMode        string // dind, sysbox or none
	image, cpu        string
	memory            string
}

func lower(labels []string) []string {
	out := make([]string, len(labels))
	for i, label := range labels {
		out[i] = phpvalue.ASCIILower(label)
	}
	return out
}

// registeredLabels are the labels of the runner at GitHub.
func (c *runnerConfig) registeredLabels() []string {
	labels := []string{"self-hosted", "linux"}
	if c.architecture != "" {
		labels = append(labels, c.architecture)
	}
	for _, label := range lower(c.labels) {
		if !slices.Contains(labels, label) {
			labels = append(labels, label)
		}
	}
	return labels
}

// matches reports whether a job asks for at least one custom label, and only for labels that the runner has. A job
// with only general labels such as "self-hosted" is left for other runners.
func (c *runnerConfig) matches(requested []string) bool {
	requested = lower(requested)
	custom, registered := lower(c.labels), c.registeredLabels()
	return slices.ContainsFunc(requested, func(label string) bool { return slices.Contains(custom, label) }) &&
		!slices.ContainsFunc(requested, func(label string) bool { return !slices.Contains(registered, label) })
}

// runnerContainer builds the commands of one runner. Every command is one line that the sudo parser accepts.
type runnerContainer struct {
	uuid   string
	config *runnerConfig
	server *stopping.Server
}

func (r *runnerContainer) usesDind() bool { return r.config.dockerMode != "none" }

func (r *runnerContainer) labels() string {
	return "--label coolify.githubRunner=true --label coolify.githubRunnerExecution=" + r.uuid + " --label " + remote.Quote("coolify.githubRunnerServer="+r.server.UUID)
}

func (r *runnerContainer) limits() string {
	flags := "--pids-limit 4096"
	if strings.TrimSpace(r.config.cpu) != "" {
		flags += " --cpus " + remote.Quote(r.config.cpu)
	}
	if strings.TrimSpace(r.config.memory) != "" {
		memory := remote.Quote(r.config.memory)
		flags += " --memory " + memory + " --memory-swap " + memory
	}
	return flags
}

func (r *runnerContainer) volumes() string {
	name := runnerName(r.uuid)
	return "-v " + name + "-sock:/var/run -v " + name + "-work:/home/runner/_work -v " + name + "-externals:/home/runner/externals"
}

// prepare creates the network and the volumes, pulls the images, and starts the Docker sidecar.
func (r *runnerContainer) prepare() []string {
	name, labels, image := runnerName(r.uuid), r.labels(), remote.Quote(r.config.image)
	login := ""
	if r.server.User != "root" {
		// No && or pipe: with them, the sudo parser can wrap the line in sudo bash -c, where $HOME is /root.
		login = `DOCKER_CONTEXT=default DOCKER_CONFIG="$(find "$HOME/.docker/config.json" -maxdepth 0 -exec dirname {} \; 2>/dev/null)" `
	}
	commands := []string{
		"docker network create " + labels + " " + name,
		// The newest version of a moving tag, or the local image when the registry does not answer.
		login + "docker pull " + image + " || docker image inspect " + image + " > /dev/null",
	}
	if !r.usesDind() {
		return commands
	}
	for _, volume := range []string{"sock", "work", "externals"} {
		commands = append(commands, "docker volume create "+labels+" "+name+"-"+volume)
	}
	dind := remote.Quote(cmp.Or(config.Get().Images.RunnerDind, "docker:29.8-dind"))
	isolation := "--privileged"
	if r.config.dockerMode == "sysbox" {
		isolation = "--runtime=sysbox-runc"
	}
	return append(commands, "docker image inspect "+dind+" > /dev/null 2>&1 || docker pull "+dind,
		"docker run -d "+isolation+" --name "+name+"-dind --network "+name+" "+labels+" "+r.limits()+" "+r.volumes()+" "+dind+" dockerd --host=unix:///var/run/docker.sock --group=123")
}

func (r *runnerContainer) dockerReady() string {
	return "docker exec " + runnerName(r.uuid) + "-dind docker version --format '{{.Server.Version}}'"
}

// start writes the registration of the runner to a file for root, starts the runner, and deletes the file. The secret is
// not in the command line of docker run.
func (r *runnerContainer) start(registration string) []string {
	name, env := runnerName(r.uuid), runnerSecrets+"/"+r.uuid+".env"
	commands := []string{
		"mkdir -p " + runnerSecrets,
		// umask 077 creates the file as 0600. rm drops a readable file of an interrupted start.
		"sh -c 'umask 077 && rm -f " + env + " && echo " + phpvalue.Base64("ACTIONS_RUNNER_INPUT_JITCONFIG="+registration+"\n") + " | base64 -d > " + env + "'",
	}
	flags := "--name " + name + " --network " + name + " " + r.labels() + " " + r.limits() + " --env-file " + env
	if !r.config.allowPullRequests {
		hook, target := runnerSecrets+"/"+r.uuid+"-job-started.sh", "/home/runner/coolify-job-started.sh"
		commands = append(commands, "echo "+phpvalue.Base64(pullRequestHook)+" | base64 -d | tee "+hook+" > /dev/null", "chmod 644 "+hook)
		flags += " -v " + hook + ":" + target + ":ro -e ACTIONS_RUNNER_HOOK_JOB_STARTED=" + target
	}
	if r.usesDind() {
		commands = append(commands, "docker exec "+name+"-dind chown 1001:123 /home/runner/_work")
		flags += " -e DOCKER_HOST=unix:///var/run/docker.sock -e RUNNER_WAIT_FOR_DOCKER_IN_SECONDS=120 " + r.volumes()
	}
	return append(commands, "docker run -d "+flags+" "+remote.Quote(r.config.image)+" /home/runner/run.sh", "rm -f "+env)
}
