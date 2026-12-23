// Package deployment plans offline comparisons with ApplicationDeploymentJob.
// Commands remain inert data in the golden transport.
package deployment

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/golden"
)

type host struct {
	Name, User, IP, Proxy string
	Settings              struct {
		Exact bool `json:"generate_exact_labels"`
	}
}
type helperInput struct {
	BuildKit   bool `json:"-"`
	Server     host
	Builder    host `json:"build_server"`
	Versions   struct{ Helper, Coolify string }
	Project    struct{ Name, Environment string }
	Deployment struct {
		UUID    string
		PR      int  `json:"pull_request_id"`
		Webhook bool `json:"is_webhook"`
	}
	Preview struct {
		Fork           *bool `json:"is_fork_pull_request"`
		SameRepository bool  `json:"is_same_repository"`
	}
	Application struct {
		UUID, Domains, Name, Redirect string
		ComposeLocation               string        `json:"docker_compose_location"`
		Files                         []previewFile `json:"file_storages"`
		Repository                    string        `json:"git_repository"`
		BaseDirectory                 string        `json:"base_directory"`
		CPUs                          string        `json:"limits_cpus"`
		BuildOptions                  string        `json:"custom_docker_build_options"`
		DockerfileLocation            string        `json:"dockerfile_location"`
		HealthCheck                   bool          `json:"health_check_enabled"`
		HealthPath                    string        `json:"health_check_path"`

		PreCommand string `json:"pre_deployment_command"`
		Image      string `json:"docker_registry_image_name"`
		Tag        string `json:"docker_registry_image_tag"`
		Port       string `json:"ports_exposes"`
		Mapping    string `json:"ports_mappings"`
		Memory     string `json:"limits_memory"`
		Branch     string `json:"git_branch"`
		Pack       string `json:"build_pack"`
		Build      string `json:"docker_compose_custom_build_command"`
		Start      string `json:"docker_compose_custom_start_command"`
		Settings   struct {
			RequireApproval *bool `json:"is_pr_deployments_public_approval_required"`
			Preserve        bool  `json:"is_preserve_repository_enabled"`
			Preview         bool  `json:"is_preview_deployments_enabled"`
			Public          bool  `json:"is_pr_deployments_public_enabled"`
			Builder         bool  `json:"is_build_server_enabled"`
		}
		Variables []struct {
			Key, Value string
			Runtime    bool `json:"is_runtime"`
			Preview    bool `json:"is_preview"`
			Build      bool `json:"is_buildtime"`
		} `json:"environment_variables"`
	}
}

var (
	identifier        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	cpuQuota          = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
	homePath          = regexp.MustCompile(`^(/[a-zA-Z0-9_-]+)+$`)
	composeFileOption = regexp.MustCompile(`^(?:-[^-]*f|--(?:file|env-file|project-directory)(?:=|$))`)
)

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Match dockerComposeCommandReadsOnlyInjectedFiles for fork previews.
// The custom command is checked for its file source and never executed.
func injectedFilesOnly(cmd string) bool {
	if strings.TrimSpace(cmd) == "" {
		return true
	}
	words := strings.Fields(strings.NewReplacer("'", " ", `"`, " ").Replace(cmd))
	if len(words) < 2 || words[0] != "docker" || words[1] != "compose" || strings.Contains(cmd, "&&") || strings.Contains(cmd, "||") {
		return false
	}
	for _, word := range words {
		if composeFileOption.MatchString(word) {
			return false
		}
	}
	return true
}

// PlanHelper covers the default Coolify network and build settings in the
// application fixtures. It stops before Git host configuration and checkout.
func PlanHelper(fixture map[string]any) golden.Transcript {
	return plan(fixture, nil)
}

func plan(fixture map[string]any, next func(helperInput, *golden.Transport) error) golden.Transcript {
	t := golden.NewTransport(fixture)
	var f helperInput
	data, err := json.Marshal(fixture)
	if err != nil || json.Unmarshal(data, &f) != nil || fixture["operation"] != "application.deploy" ||
		!identifier.MatchString(f.Deployment.UUID) || !identifier.MatchString(f.Versions.Helper) {
		return t.Transcript(errors.New("invalid helper input"))
	}
	app, deploy := f.Application, f.Deployment
	if next != nil && !f.validScalars() {
		return t.Transcript(errors.New("unsupported deployment values"))
	}
	if app.CPUs != "" && !cpuQuota.MatchString(app.CPUs) {
		return t.Transcript(errors.New("invalid CPU quota"))
	}
	fork := deploy.PR != 0 && !f.Preview.SameRepository
	// GoldenHarness reports the final visible line from the job failure log.
	rejected := errors.New("failed: " + strings.Repeat("=", 40))
	if deploy.PR != 0 && deploy.Webhook && (!app.Settings.Preview || fork && !app.Settings.Public) {
		return t.Transcript(rejected)
	}
	server := f.Server
	if app.Settings.Builder {
		server = f.Builder
	}
	sudo := ""
	if server.User != "root" {
		sudo = "sudo "
	}
	call := func(script string) string {
		return strings.TrimSpace(t.Call(golden.Call{Via: "batch", Host: server.Name, Script: script}).Stdout)
	}
	if !app.Settings.Builder {
		call(sudo + "docker network inspect 'coolify' -f '{{json .Containers}}' ")
	}
	version := call(sudo + "docker version --format '{{.Server.Version}}'")
	var major, minor int
	fmt.Sscanf(version, "%d.%d", &major, &minor)
	if major > 18 || major == 18 && minor >= 9 {
		buildx := call(sudo + "docker buildx version >/dev/null 2>&1 && " + sudo + "echo 'available' || " + sudo + "echo 'not-available'")
		probe := func(cmd string) string {
			if sudo != "" {
				cmd = sudo + "bash -c " + quote(cmd)
			}
			return call(cmd)
		}
		if buildx == "available" || probe(`DOCKER_BUILDKIT=1 docker build --help 2>&1 | grep -q '\-\-progress' && echo 'supported' || echo 'not-supported'`) == "supported" {
			f.BuildKit = true
			probe("docker build --help 2>&1 | grep -q 'secret' && echo 'supported' || echo 'not-supported'")
		}
	}
	if fork && app.Pack == "dockercompose" && (!injectedFilesOnly(app.Build) || !injectedFilesOnly(app.Start)) {
		call(sudo + "docker stop --time=30 " + quote(deploy.UUID))
		return t.Transcript(rejected)
	}

	if err := f.startHelper(t); err != nil {
		return t.Transcript(err)
	}
	if next != nil {
		return t.Transcript(next(f, t))
	}
	return t.Transcript(nil)
}

func removeHelper(id string) string {
	script := `if command -v timeout >/dev/null 2>&1; then output=$(timeout -k 10s 60s docker rm -f ` + quote(id) + ` 2>&1); exit_code=$?; else output=''; exit_code=124; fi; if [ "$exit_code" -eq 124 ]; then echo '__COOLIFY_CONTAINER_REMOVE_TIMEOUT__'; elif [ "$exit_code" -ne 0 ] && printf '%s' "$output" | grep -q 'No such container:'; then exit 0; elif [ "$exit_code" -ne 0 ]; then printf '%s\n' "$output" >&2; else printf '%s\n' "$output"; fi; exit $exit_code`
	return "bash -c " + quote(script)
}

func (f helperInput) buildFlags() string {
	app, pr := f.Application, f.Deployment.PR
	if app.Pack == "dockerimage" {
		return ""
	}
	var flags []string
	add := func(key, val string) { flags = append(flags, "-e "+quote(key+"="+val)) }
	if app.Domains != "" {
		domain, err := url.Parse(app.Domains)
		if err == nil && domain.Hostname() != "" {
			if pr != 0 {
				domain.Host = strconv.Itoa(pr) + "." + domain.Host
			}
			add("COOLIFY_URL", domain.String())
			add("COOLIFY_FQDN", domain.Hostname())
		}
	}
	if app.Pack != "dockercompose" {
		branch := app.Branch
		if pr != 0 {
			branch = fmt.Sprintf("pull/%d/head", pr)
		}
		add("COOLIFY_BRANCH", branch)
		add("COOLIFY_RESOURCE_UUID", app.UUID)
	}
	for _, v := range app.Variables {
		if v.Build && v.Preview == (pr != 0) {
			add(v.Key, v.Value)
		}
	}
	if len(flags) == 0 {
		return ""
	}
	return strings.Join(flags, " ") + " -e DOCKER_CONFIG=/root/.docker"
}

func (f helperInput) startHelper(t *golden.Transport) error {
	app, deploy := f.Application, f.Deployment
	server := f.Server
	if app.Settings.Builder {
		server = f.Builder
	}
	sudo := ""
	if server.User != "root" {
		sudo = "sudo "
	}
	call := func(script string) string {
		return strings.TrimSpace(t.Call(golden.Call{Via: "batch", Host: server.Name, Script: script}).Stdout)
	}
	home := call("echo $HOME")
	if !homePath.MatchString(home) {
		return errors.New("invalid home directory")
	}
	call(sudo + "mkdir -p " + home + "/.docker/buildx")
	candidates := []string{home + "/.docker/config.json"}
	if sudo != "" {
		candidates = append(candidates, "/root/.docker/config.json")
	}
	config := ""
	for _, file := range candidates {
		if call(sudo+"test -f "+file+" && "+sudo+"echo 'OK' || "+sudo+"echo 'NOK'") == "OK" {
			config = "-v " + file + ":/root/.docker/config.json:ro "
			break
		}
	}
	caPaths := []string{
		"/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt", "/etc/ssl/ca-bundle.pem",
		"/etc/pki/tls/cacert.pem", "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem", "/etc/ssl/cert.pem",
	}
	ca := call("for f in " + strings.Join(caPaths, " ") + `; do if [ -f "$f" ]; then echo "$f"; break; fi; done`)
	caMount := ""
	if slices.Contains(caPaths, ca) {
		caMount = " --mount type=bind,source=" + ca + ",target=/etc/ssl/certs/coolify-host-ca-certificates.crt,readonly"
	}
	network, spacing := "--network 'coolify' ", " "
	if app.Settings.Builder {
		if config == "" {
			return errors.New("missing builder registry config")
		}
		network, spacing = "", ""
	}
	call(sudo + removeHelper(deploy.UUID))
	call(sudo + "docker run -d " + network + "--name " + deploy.UUID + " " + f.buildFlags() + " --rm " + config + "-v " + home + "/.docker/buildx:/root/.docker/buildx" + caMount + " -v /var/run/docker.sock:/var/run/docker.sock " + spacing + "docker.io/coollabsio/coolify-helper:" + f.Versions.Helper)
	execPrefix := sudo + "docker exec " + deploy.UUID + " bash -c "
	if caMount != "" {
		call(execPrefix + quote("cat /etc/ssl/certs/coolify-host-ca-certificates.crt >> /etc/ssl/certs/ca-certificates.crt"))
	}
	call(execPrefix + quote("mkdir -p /artifacts/"+deploy.UUID))
	return nil
}
