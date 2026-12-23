package deployment

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"app/internal/golden"
)

var (
	simpleComposeValue = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_./-]*$`)
	composeLocation    = regexp.MustCompile(`^(/[a-zA-Z0-9_][a-zA-Z0-9_.-]*)+\.ya?ml$`)
	composeName        = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_. -]*$`)
)

func composeScalar(s string) string {
	if simpleComposeValue.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// A single, image-only Compose service uses its own network and env_file.
// Only explicitly supplied ports and host variables belong in this environment.
func (f helperInput) serviceYAML(name, image, command, branch, network, stamp, serviceKey string) string {
	a := f.Application
	resource := name + "-" + a.UUID
	container := resource + "-" + stamp
	networkSettings := " null"
	if f.Deployment.PR != 0 {
		suffix := "-pr-" + strconv.Itoa(f.Deployment.PR)
		resource += suffix
		container = resource
		networkSettings = "\n                aliases:\n                    - " + name + suffix
	}
	var b strings.Builder
	fmt.Fprintf(&b, "services:\n    %s:\n        image: %s\n", name, composeScalar(image))
	if command != "" {
		fmt.Fprintf(&b, "        command: %s\n", composeScalar(command))
	}
	fmt.Fprintf(&b, "        container_name: %s\n        restart: unless-stopped\n        labels:\n", container)
	for _, label := range f.imageLabels() {
		if strings.HasPrefix(label, "coolify.name=") {
			label = "coolify.name=" + resource
		}
		fmt.Fprintf(&b, "            - %s\n", label)
	}
	fmt.Fprintf(&b, `        networks:
            %s:%s
        environment:
            COOLIFY_BRANCH: %s
            COOLIFY_RESOURCE_UUID: %s
            COOLIFY_CONTAINER_NAME: %s
            COOLIFY_APP_NAME: %s
            COOLIFY_PROJECT_NAME: %s
            COOLIFY_ENVIRONMENT_NAME: %s
            COOLIFY_SERVER_IP: %s
            %s: %s
        env_file:
            - .coolify.%s.env
networks:
    %s:
        name: %s
        external: true
`, network, networkSettings, composeScalar(strconv.Quote(branch)), a.UUID, container, composeScalar(a.Name), composeScalar(f.Project.Name), composeScalar(f.Project.Environment), composeScalar(f.Server.IP), serviceKey, name, name, network, network)
	return b.String()
}

func (f helperInput) deployComposeService(t *golden.Transport, commit, name, image, command string) error {
	a, s, d := f.Application, f.Server, f.Deployment
	// parseSimpleCompose validates name, image and command. Both checkout
	// paths reject custom builds and validate start commands before planning.
	if !composeLocation.MatchString(a.ComposeLocation) || a.Domains != "" || len(a.Variables) > 0 {
		return errors.New("unsupported Compose service")
	}
	dir, work := f.directory(), f.workDir()
	project, network, branch := a.UUID, a.UUID, a.Branch
	if d.PR != 0 {
		pr := strconv.Itoa(d.PR)
		project += "-pr-" + pr
		network += "-" + pr
		branch = "pull/" + pr + "/head"
	}
	sudo, chain := "", ""
	if s.User != "root" {
		sudo, chain = "sudo ", "sudo  "
	}
	batch := func(cmd string) golden.Reply {
		return t.Call(golden.Call{Via: "batch", Host: s.Name, Script: sudo + cmd})
	}
	helper := func(cmd string) golden.Reply { return batch("docker exec " + d.UUID + " bash -c " + quote(cmd)) }
	serviceKey := "SERVICE_NAME_" + strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(name))
	compose := f.serviceYAML(name, image, command, branch, network, t.Now.Format("20060102T150405"), serviceKey)
	path := work + a.ComposeLocation
	batch("docker exec " + d.UUID + " rm -f " + path)
	t.Stdin(s.Name, sudo+"docker exec -i "+d.UUID+" tee "+path+" > /dev/null", compose)

	const buildFile = "/artifacts/build-time.env"
	helper(writeEncoded(buildFile, ""))
	t.WriteFile("helper", buildFile, "COOLIFY_URL=''\nCOOLIFY_FQDN=''\n"+serviceKey+"="+quote(name))
	composeCmd := func(env string) string {
		return "COOLIFY_BRANCH=" + quote(branch) + " COOLIFY_RESOURCE_UUID=" + quote(a.UUID) + "  docker compose --env-file " + env + " --project-name " + project + " --project-directory " + work + " -f " + path
	}
	build := composeCmd(buildFile) + " build --pull"
	if f.BuildKit {
		build = "DOCKER_BUILDKIT=1 " + build
	}
	if helper(build).ExitCode != 0 {
		return errors.New("Compose build failed")
	}

	env := fmt.Sprintf(`SOURCE_COMMIT="%s"
COOLIFY_URL=""
COOLIFY_FQDN=""
COOLIFY_RESOURCE_UUID="%s"
COOLIFY_APP_NAME="%s"
COOLIFY_PROJECT_NAME="%s"
COOLIFY_ENVIRONMENT_NAME="%s"
COOLIFY_SERVER_IP="%s"
%s=%s`, commit, a.UUID, a.Name, f.Project.Name, f.Project.Environment, s.IP, serviceKey, name)
	for _, file := range []string{"/.env", "/.coolify." + name + ".env"} {
		local, remote := work+file, dir+file
		helper("rm -f " + local + " && " + writeEncoded(local, ""))
		t.WriteFile("helper", local, env)
		batch("rm -f " + remote)
		batch(writeEncoded(remote, sudo))
		t.WriteFile(s.Name, remote, env)
		if file == "/.env" && d.PR == 0 {
			batch("rm -f -- " + remote + "-main && " + chain + "cp -- " + remote + " " + remote + "-main")
		}
	}
	run := composeCmd(work + "/.env")
	if helper(run+" pull --ignore-buildable "+quote(name)).ExitCode != 0 {
		return errors.New("Compose pull failed")
	}
	if ps := batch(containerQuery(a.UUID, sudo)); ps.ExitCode != 0 || strings.TrimSpace(ps.Stdout) != "" {
		return errors.New("expected no prior Compose containers")
	}
	or := " || " + chain
	batch("docker network inspect " + quote(network) + " >/dev/null 2>&1" + or + "docker network create --attachable " + quote(network) + " >/dev/null" + or + "true")
	batch("docker network connect --gw-priority -1 " + quote(network) + " coolify-proxy >/dev/null 2>&1" + or + "docker network connect " + quote(network) + " coolify-proxy >/dev/null 2>&1" + or + "true")
	const inspect = `{"name":{{json .Name}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"imageVolumes":{{json .Config.Volumes}},"mounts":{{json .Mounts}}}`
	batch("docker ps -aq --filter " + quote("label=com.docker.compose.project="+a.UUID) + " | " + sudo + "xargs -r docker inspect --format " + quote(inspect) + " 2>/dev/null" + or + "true")
	f.saveCompose(t, compose)
	start := run + " up -d"
	if a.Start != "" {
		start = "cd " + work + " && docker compose -f " + path + " --env-file " + work + "/.env --project-directory " + work + " " + strings.TrimPrefix(a.Start, "docker compose ")
	}
	if helper(start).ExitCode != 0 {
		return errors.New("Compose start failed")
	}
	f.saveCompose(t, compose)
	batch("docker stop --time=30 " + quote(d.UUID))
	return nil
}
