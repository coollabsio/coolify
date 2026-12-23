package deployment

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"app/internal/golden"
)

// PlanDockerfile plans a first deployment from Git with a local builder.
func PlanDockerfile(fixture map[string]any, pins string) golden.Transcript {
	return plan(fixture, func(f helperInput, t *golden.Transport) error {
		if f.Application.Pack != "dockerfile" || f.Application.Image != "" || f.Application.Settings.Builder || f.Deployment.PR != 0 || len(f.Application.Variables) > 0 {
			return errors.New("unsupported Dockerfile deployment")
		}
		commit, err := f.checkout(t, pins)
		if err != nil {
			return err
		}
		if err = f.dockerfileBuild(t, commit); err != nil {
			return err
		}
		return f.afterBuild(t, commit)
	})
}

// dockerfileBuild uses the default build arguments without BuildKit secrets.
// The planner handles only repository-root builds without user build variables.
func (f helperInput) dockerfileBuild(t *golden.Transport, commit string) error {
	a, d := &f.Application, f.Deployment
	if !identifier.MatchString(a.UUID) || !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(commit) ||
		(a.BaseDirectory != "" && a.BaseDirectory != "/") || !regexp.MustCompile(`^(/[a-zA-Z0-9_][a-zA-Z0-9_.-]*)+$`).MatchString(a.DockerfileLocation) {
		return errors.New("unsupported Dockerfile path or revision")
	}
	for _, v := range a.Variables {
		if v.Build && v.Preview == (d.PR != 0) {
			return errors.New("unsupported custom Dockerfile build variable")
		}
	}
	f.makeDirectories(t)
	server := f.Server
	image := a.UUID + ":" + commit
	if a.Settings.Builder {
		server = f.Builder
	}
	if a.Image != "" || a.Settings.Builder {
		if !cacheImagePattern.MatchString(a.Image) {
			return errors.New("invalid registry image")
		}
		image = a.Image + ":" + commit
	}
	if d.PR != 0 {
		image = a.UUID + ":" + f.previewTag()
		a.Branch = fmt.Sprintf("pull/%d/head", d.PR)
		if a.Domains != "" {
			domain, err := url.Parse(a.Domains)
			if err != nil || domain.Hostname() == "" {
				return errors.New("invalid preview domain")
			}
			domain.Host = fmt.Sprintf("%d.%s", d.PR, domain.Host)
			a.Domains = domain.String()
		}
	}
	options, err := dockerBuildOptions(a.BuildOptions, a.Branch, a.UUID, commit)
	if err != nil {
		return err
	}
	root := f.workDir()
	path := root + a.DockerfileLocation
	prefix := "docker exec " + d.UUID + " bash -c "
	if server.User != "root" {
		prefix = "sudo " + prefix
	}
	run := func(command string) golden.Reply {
		return t.Call(golden.Call{Via: "batch", Host: server.Name, Script: prefix + quote(command)})
	}
	write := func(path, contents string) error {
		if run(writeEncoded(path, "")).ExitCode != 0 {
			return errors.New("failed to write Dockerfile build input")
		}
		t.WriteFile("helper", path, contents)
		return nil
	}
	if d.PR == 0 {
		run("cat " + path)
	}
	domain, err := url.Parse(a.Domains)
	if err != nil || (a.Domains != "" && domain.Hostname() == "") || strings.ContainsAny(a.Branch+a.Domains, "\r\n") {
		return errors.New("invalid Dockerfile environment")
	}
	var env, declarations, args []string
	for _, pair := range [][2]string{{"COOLIFY_URL", a.Domains}, {"COOLIFY_FQDN", domain.Hostname()}, {"COOLIFY_BRANCH", a.Branch}, {"COOLIFY_RESOURCE_UUID", a.UUID}} {
		key, value := pair[0], pair[1]
		env = append(env, key+"="+quote(value))
		if value != "" {
			declarations = append(declarations, "ARG "+key+"="+value)
			args = append(args, "--build-arg "+quote(key))
		}
	}
	if err := write("/artifacts/build-time.env", strings.Join(env, "\n")); err != nil {
		return err
	}
	source := run("cat " + path)
	// The PHP golden normalizer masks the per-instance build secrets hash.
	const hash = "COOLIFY_BUILD_SECRETS_HASH=<hash>"
	declarations = append(declarations, "ARG "+hash)
	args = append(args, "--build-arg "+quote(hash))
	// The build command still passes both domain keys when they are empty.
	if a.Domains == "" {
		args = append(args, "--build-arg 'COOLIFY_URL'", "--build-arg 'COOLIFY_FQDN'")
	}
	if body := injectDockerfileArgs(source.Stdout, declarations); body != "" {
		if err := write(path, body); err != nil {
			return err
		}
	}
	build, progress := "docker build", ""
	if f.BuildKit {
		build, progress = "DOCKER_BUILDKIT=1 docker build", " --progress plain"
	}
	script := "cd " + root + " && set -a && source /artifacts/build-time.env && set +a && export DOCKER_CONFIG=/root/.docker && " + build + "  " + options + " --network host -f " + path + progress + " -t " + image + " " + strings.Join(args, " ") + " " + root
	if err := write("/artifacts/build.sh", script); err != nil {
		return err
	}
	run("cat /artifacts/build.sh")
	if run("bash /artifacts/build.sh").ExitCode != 0 {
		return errors.New("Dockerfile build failed")
	}
	return nil
}

var (
	dockerEscape  = regexp.MustCompile("(?i)^#\\s*escape\\s*=\\s*([\\\\`])$")
	dockerHeredoc = regexp.MustCompile(`(?:^|[^<])<<-?["']?([a-zA-Z_][a-zA-Z_0-9]*)`)
)

// Insert stage arguments only after the final line of each FROM instruction.
// A blank result indicates that no stage was found and no rewrite is needed.
func injectDockerfileArgs(source string, declarations []string) string {
	var result, terminators []string
	escape := "\\"
	keyword := ""
	continued, found := false, false
	for _, line := range strings.Split(strings.TrimSpace(source), "\n") {
		result = append(result, line)
		text := strings.TrimSpace(line)
		if len(terminators) > 0 {
			if text == terminators[0] {
				terminators = terminators[1:]
			}
			continue
		}
		if text == "" || strings.HasPrefix(text, "#") {
			if keyword == "" {
				if match := dockerEscape.FindStringSubmatch(text); match != nil {
					escape = match[1]
				}
			}
			continue
		}
		if !continued {
			keyword = strings.ToUpper(strings.Fields(text)[0])
		}
		continued = strings.HasSuffix(text, escape)
		switch keyword {
		case "FROM":
			if !continued {
				result = append(result, declarations...)
				found = true
			}
		case "RUN", "COPY", "ADD":
			for _, match := range dockerHeredoc.FindAllStringSubmatch(line, -1) {
				terminators = append(terminators, match[1])
			}
		}
	}
	if !found {
		return ""
	}
	return strings.Join(result, "\n")
}
