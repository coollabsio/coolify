package deployment

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/golden"
)

// The offline generator emits only the simple scalar forms supported by
// its Compose and dotenv writers. Reject other forms before rendering.
func (f helperInput) validScalars() bool {
	a := f.Application
	if !identifier.MatchString(f.Server.User) || !identifier.MatchString(f.Server.IP) || !identifier.MatchString(f.Versions.Coolify) || !identifier.MatchString(a.UUID) || a.Settings.Builder && !identifier.MatchString(f.Builder.User) {
		return false
	}
	if !composeName.MatchString(a.Name) || !composeName.MatchString(f.Project.Name) || !composeName.MatchString(f.Project.Environment) {
		return false
	}
	if a.Branch != "" && !simpleComposeValue.MatchString(a.Branch) {
		return false
	}
	if a.Pack == "dockercompose" {
		return true
	}
	return validImageDomains(a.Domains) && regexp.MustCompile(`^[0-9]+$`).MatchString(a.Port) &&
		(a.Mapping == "" || regexp.MustCompile(`^[0-9]+:[0-9]+$`).MatchString(a.Mapping)) &&
		(a.Memory == "" || regexp.MustCompile(`^[0-9]+[kmg]$`).MatchString(a.Memory))
}

// PlanImage models first deployments and rolling updates of a single image.
func PlanImage(fixture map[string]any, pins string) golden.Transcript {
	return plan(fixture, func(f helperInput, t *golden.Transport) error {
		a := f.Application
		if a.Pack != "dockerimage" || a.BaseDirectory != "" || a.Settings.Builder || f.Deployment.PR != 0 || len(a.Variables) > 0 ||
			!identifier.MatchString(a.Tag) || !regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*$`).MatchString(a.Image) {
			return errors.New("unsupported image deployment")
		}
		return f.deployImage(t, pins)
	})
}

func fileRef(path string) string { return "<file " + path + ">" }

func writeEncoded(path, sudo string) string {
	return "echo " + quote(fileRef(path)) + " | " + sudo + "base64 -d | " + sudo + "tee " + path + " > /dev/null"
}

func gitSetup(t *golden.Transport, deploy, pins string) (string, error) {
	var hosts []string
	for _, line := range strings.Split(strings.TrimSpace(pins), "\n") {
		names, _, _ := strings.Cut(line, " ")
		for _, host := range strings.Split(names, ",") {
			host, _, _ = strings.Cut(strings.ToLower(host), "]:")
			host = strings.TrimPrefix(host, "[")
			if !identifier.MatchString(host) {
				return "", errors.New("invalid provider host")
			}
			if !slices.Contains(hosts, host) {
				hosts = append(hosts, host)
			}
		}
	}
	base := "/root/.ssh/coolify_git_" + deploy
	known, config := base+".known_hosts", base+".config"
	t.WriteFile("helper", known, strings.TrimSpace(pins)+"\n")
	t.WriteFile("helper", config, "Host "+strings.Join(hosts, " ")+"\n    StrictHostKeyChecking yes\nHost *\n    StrictHostKeyChecking accept-new\n    UserKnownHostsFile "+known+"\n    HashKnownHosts no\n    Include ~/.ssh/config /etc/ssh/ssh_config\n")
	return "mkdir -p /root/.ssh && " + writeEncoded(known, "") + " && " + writeEncoded(config, ""), nil
}

func (f helperInput) deployImage(t *golden.Transport, pins string) error {
	d, s := f.Deployment.UUID, f.Server
	sudo := ""
	if s.User != "root" {
		sudo = "sudo "
	}
	batch := func(script string) golden.Reply {
		return t.Call(golden.Call{Via: "batch", Host: s.Name, Script: sudo + script})
	}
	helper := func(script string) { batch("docker exec " + d + " bash -c " + quote(script)) }
	git, err := gitSetup(t, d, pins)
	if err != nil {
		return err
	}
	helper(git)
	f.makeDirectories(t)
	return f.afterBuild(t, "HEAD")
}

func (f helperInput) directory() string {
	dir := "/data/coolify/applications/" + f.Application.UUID
	if f.Deployment.PR != 0 {
		dir += fmt.Sprintf("-pr-%d", f.Deployment.PR)
	}
	return dir
}

func (f helperInput) workDir() string {
	return "/artifacts/" + f.Deployment.UUID + strings.TrimSuffix(f.Application.BaseDirectory, "/")
}

func mkdirConfig(dir string, s host) string {
	mkdir := "mkdir -p " + dir
	if s.User != "root" {
		mkdir = "sudo " + mkdir + " && sudo  find " + dir + " -user root -exec chown -h " + s.User + ":" + s.User + " {} + && sudo  chmod o-rwx " + dir
	}
	return mkdir
}

func (f helperInput) makeDirectories(t *golden.Transport) {
	mkdir := func(s host) {
		if s.User == "root" {
			t.Call(golden.Call{Via: "batch", Host: s.Name, Script: "mkdir -p /data/coolify && chmod 700 /data/coolify || true"})
		}
		t.Call(golden.Call{Via: "batch", Host: s.Name, Script: mkdirConfig(f.directory(), s)})
	}
	s := f.Server
	if f.Application.Settings.Builder {
		mkdir(s)
		s = f.Builder
	}
	sudo := ""
	if s.User != "root" {
		sudo = "sudo "
	}
	t.Call(golden.Call{Via: "batch", Host: s.Name, Script: sudo + "docker exec " + f.Deployment.UUID + " bash -c " + quote("mkdir -p "+f.workDir())})
	mkdir(s)
}

func (f helperInput) deploymentCompose(t *golden.Transport, commit string) string {
	if f.Application.Pack != "dockerimage" {
		if f.Application.Image == "" {
			f.Application.Image = f.Application.UUID
		}
		f.Application.Tag = commit
	}
	if f.Deployment.PR != 0 {
		f.Application.Tag = f.previewTag()
		return f.imageCompose(f.previewContainer())
	}
	return f.imageCompose(f.Application.UUID + "-" + t.Now.Format("20060102T150405"))
}

func (f helperInput) afterBuild(t *golden.Transport, commit string) error {
	return f.deployBuiltImage(t, commit, nil)
}

func (f helperInput) deployBuiltImage(t *golden.Transport, commit string, registry *registryFixture) error {
	s := f.Server
	if !f.Application.Settings.Builder {
		f.Builder = f.Server
	}
	a, d := f.Application, f.Deployment.UUID
	sudo, buildSudo := "", ""
	dockerConfig := ""
	if f.Server.User != "root" {
		sudo = "sudo "
		dockerConfig = `DOCKER_CONTEXT=default DOCKER_CONFIG="$(sudo find "$HOME/.docker/config.json" -maxdepth 0 -exec dirname {} \; 2>/dev/null)" `
	}
	if f.Builder.User != "root" {
		buildSudo = "sudo "
	}
	batch := func(cmd string) golden.Reply {
		return t.Call(golden.Call{Via: "batch", Host: f.Server.Name, Script: sudo + cmd})
	}
	build := func(cmd string) golden.Reply {
		return t.Call(golden.Call{Via: "batch", Host: f.Builder.Name, Script: buildSudo + cmd})
	}
	helper := func(cmd string) golden.Reply { return build("docker exec " + d + " bash -c " + quote(cmd)) }
	container := a.UUID + "-" + t.Now.Format("20060102T150405")
	work, dir := f.workDir(), f.directory()
	runtime, project := f, a.UUID
	preview := f.Deployment.PR != 0
	if preview {
		container = f.previewContainer()
		project = container
		runtime.Application.Branch = fmt.Sprintf("pull/%d/head", f.Deployment.PR)
		runtime.Application.Domains = strings.Replace(a.Domains, "://", fmt.Sprintf("://%d.", f.Deployment.PR), 1)
	}
	env := runtime.runtimeEnv(commit, container)
	local, remote := work+"/.env", dir+"/.env"
	helper("rm -f " + local + " && " + writeEncoded(local, ""))
	t.WriteFile("helper", local, env)
	batch("rm -f " + remote)
	batch(writeEncoded(remote, sudo))
	t.WriteFile(s.Name, remote, env)
	if preview && !f.previewImageAllowed(batch) {
		f.saveConfig(t, commit)
		batch("docker stop --time=30 " + quote(d))
		return errors.New("failed: " + strings.Repeat("=", 40))
	}

	compose := f.deploymentCompose(t, commit)
	// PHP saves the local deployment configuration even if the registry
	// rejects the push. A separate builder hands it off before Compose starts.
	saved := false
	finish := func(err error) error {
		if !saved {
			f.saveCompose(t, compose)
		}
		build("docker stop --time=30 " + quote(d))
		if err != nil {
			build(removeHelper(container))
		}
		return err
	}
	if registry != nil {
		image := a.Image + ":" + commit
		if !registry.allowPush() || build("docker images --format '{{json .}}' "+image).ExitCode != 0 || helper("docker push "+quote(image)).ExitCode != 0 {
			return finish(errors.New("failed: Deployment failed. Removing the new version of your application."))
		}
	}
	local = work + "/docker-compose.yaml"
	build("docker exec " + d + " rm -f " + local)
	t.Stdin(f.Builder.Name, buildSudo+"docker exec -i "+d+" tee "+local+" > /dev/null", compose)
	if a.Settings.Builder {
		f.saveCompose(t, compose)
		saved = true
	}
	ps := batch(containerQuery(a.UUID, sudo))
	if ps.ExitCode != 0 || (a.Mapping != "" && strings.TrimSpace(ps.Stdout) != "") {
		return finish(errors.New("unexpected container list"))
	}
	if preview {
		batch("docker stop --time=30 " + quote(container))
		batch(removeHelper(container))
		f.probePreviewFiles(batch, sudo)
	}
	batch("touch " + dir + "/.env")
	or := " || "
	if sudo != "" {
		or += "sudo  "
	}
	batch("docker network connect --gw-priority -1 'coolify' coolify-proxy >/dev/null 2>&1" + or + "docker network connect 'coolify' coolify-proxy >/dev/null 2>&1" + or + "true")
	cmd := "docker compose --project-name " + project + " --project-directory " + work
	vars := strings.ReplaceAll(runtime.simpleBuildEnv(), "\n", " ")
	var up golden.Reply
	switch {
	case a.Pack == "dockerimage":
		if helper(cmd+" pull").ExitCode != 0 {
			return finish(errors.New("failed to pull image"))
		}
		up = helper(" " + cmd + " up --build -d")
	case a.Settings.Builder:
		up = batch(dockerConfig + vars + "  docker compose --project-name " + a.UUID + " --project-directory " + dir + " -f " + dir + "/docker-compose.yaml up --pull always --build -d")
	default:
		up = helper(vars + "  " + cmd + " -f " + local + " up --build -d")
	}
	if up.ExitCode != 0 {
		return finish(errors.New("failed to start application"))
	}
	var rollErr error
	if !preview && a.Mapping == "" {
		rollErr = f.rollingUpdate(t, batch, sudo, container, ps.Stdout)
	}
	return finish(rollErr)
}

func (f helperInput) saveConfig(t *golden.Transport, commit string) {
	f.saveCompose(t, f.deploymentCompose(t, commit))
}

func (f helperInput) saveCompose(t *golden.Transport, compose string) {
	a, s, dir := f.Application, f.Server, f.directory()
	remote := dir + "/docker-compose.yaml"
	if f.Deployment.PR != 0 {
		remote = fmt.Sprintf("%s/docker-compose-pr-%d.yaml", dir, f.Deployment.PR)
	}
	sudo := ""
	if s.User != "root" {
		sudo = "sudo "
	}
	batch := func(script string) golden.Reply {
		return t.Call(golden.Call{Via: "batch", Host: s.Name, Script: sudo + script})
	}
	readme := dir + "/README.md"
	t.Call(golden.Call{Via: "batch", Host: s.Name, Script: mkdirConfig(dir, s)})
	batch("rm -f " + remote + " " + readme)
	t.Stdin(s.Name, sudo+"tee "+remote+" > /dev/null", compose)
	batch("echo " + quote(fileRef(readme)) + " | " + sudo + "tee " + readme + " > /dev/null")
	t.WriteFile(s.Name, readme, "Resource name: "+a.Name+"\nLatest Deployment Date: "+t.Now.Format("2006-01-02 15:04:05")+"\n")
}

func containerQuery(id, sudo string) string {
	var queries []string
	for _, filter := range []string{"label=coolify.applicationUuid=" + id, "label=com.docker.compose.project=" + id, "name=" + id} {
		cmd := "docker ps -a "
		if len(queries) > 0 {
			cmd += "--filter 'label=coolify.applicationId' "
		}
		queries = append(queries, cmd+"--filter "+quote(filter)+" --format '{{json .}}'")
	}
	return strings.Join(queries, "\n"+sudo)
}

func (f helperInput) runtimeEnv(commit, container string) string {
	a := f.Application
	urls, hosts := imageDomains(a.Domains)
	return fmt.Sprintf(`SOURCE_COMMIT="%s"
COOLIFY_URL="%s"
COOLIFY_FQDN="%s"
COOLIFY_BRANCH="%s"
COOLIFY_RESOURCE_UUID="%s"
COOLIFY_CONTAINER_NAME="%s"
COOLIFY_APP_NAME="%s"
COOLIFY_PROJECT_NAME="%s"
COOLIFY_ENVIRONMENT_NAME="%s"
COOLIFY_SERVER_IP="%s"
%sPORT=%s
HOST=0.0.0.0`, commit, urls, hosts, a.Branch, a.UUID, container, a.Name, f.Project.Name, f.Project.Environment, f.Server.IP, f.nixRuntime(), a.Port)
}
