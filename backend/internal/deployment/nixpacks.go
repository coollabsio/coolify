package deployment

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"app/internal/golden"
)

var nixKey = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// PlanNixpacks models a local Node build with plain environment variables.
func PlanNixpacks(fixture map[string]any, pins string) golden.Transcript {
	return plan(fixture, func(f helperInput, t *golden.Transport) error {
		a := f.Application
		if a.Pack != "nixpacks" || a.Settings.Builder || f.Deployment.PR != 0 || !f.BuildKit || a.Image != "" || a.BuildOptions != "" || !regexp.MustCompile(`^https://[a-zA-Z0-9.-]+$`).MatchString(a.Domains) {
			return errors.New("unsupported Nixpacks deployment")
		}
		for _, v := range a.Variables {
			if !nixKey.MatchString(v.Key) || strings.ContainsAny(v.Value, "\r\n$`\\\"") {
				return errors.New("unsupported Nixpacks variable")
			}
		}
		commit, err := f.checkout(t, pins)
		if err != nil {
			return err
		}
		if err = f.nixBuild(t, commit); err != nil {
			return err
		}
		return f.afterBuild(t, commit)
	})
}

func (f helperInput) nixBuild(t *golden.Transport, commit string) error {
	a := f.Application
	work := f.workDir()
	prefix := "docker exec " + f.Deployment.UUID + " bash -c "
	if f.Server.User != "root" {
		prefix = "sudo " + prefix
	}
	run := func(command string) golden.Reply {
		return t.Call(golden.Call{Via: "batch", Host: f.Server.Name, Script: prefix + quote(command)})
	}
	write := func(path, contents string) bool {
		if run(writeEncoded(path, "")).ExitCode != 0 {
			return false
		}
		t.WriteFile("helper", path, contents)
		return true
	}
	coolify := [][2]string{{"COOLIFY_URL", a.Domains}, {"COOLIFY_FQDN", strings.TrimPrefix(a.Domains, "https://")}, {"COOLIFY_BRANCH", a.Branch}, {"COOLIFY_RESOURCE_UUID", a.UUID}}
	cmd := "nixpacks plan -f json"
	var env, args []string
	var overrides [][2]string
	nodeVersion := "22"
	for _, v := range a.Variables {
		if v.Preview {
			continue
		}
		if v.Key == "NIXPACKS_NODE_VERSION" {
			nodeVersion = v.Value
		} else if strings.HasPrefix(v.Key, "NIXPACKS_") && v.Value != "" {
			cmd += " --env " + quote(v.Key+"="+v.Value)
		}
		if !v.Build {
			continue
		}
		overrides = append(overrides, [2]string{v.Key, v.Value})
		env = append(env, v.Key+"=\""+v.Value+"\"")
		args = append(args, quote(v.Key))
	}
	cmd += " --env " + quote("NIXPACKS_NODE_VERSION="+nodeVersion)
	for _, v := range coolify {
		cmd += " --env " + quote(v[0]+"="+v[1])
		args = append(args, quote(v[0]))
	}
	env = append(env, f.simpleBuildEnv())
	plan := run(cmd + " " + work)
	detected := run("nixpacks detect " + work)
	if plan.ExitCode != 0 || detected.ExitCode != 0 || strings.TrimSpace(detected.Stdout) != "node" {
		return errors.New("unsupported Nixpacks provider")
	}
	config, extra, err := nixConfig(plan.Stdout, append(overrides, coolify...))
	if err != nil {
		return err
	}
	f.makeDirectories(t)
	const configFile = "/artifacts/thegameplan.json"
	const buildFile = "/artifacts/build.sh"
	if !write("/artifacts/build-time.env", strings.Join(env, "\n")) || !write(configFile, config) {
		return errors.New("cannot write Nixpacks inputs")
	}
	image := a.UUID + ":" + commit
	if run("nixpacks build -c "+configFile+" --cache-key "+quote(a.UUID)+" --no-error-without-start -n "+image+" "+work+" -o "+work).ExitCode != 0 {
		return errors.New("cannot generate Nixpacks Dockerfile")
	}
	dockerfile := work + "/.nixpacks/Dockerfile"
	run("cat " + dockerfile)
	args = append(args, extra...)
	// GoldenHarness hides the per-instance build hash.
	args = append(args, quote("COOLIFY_BUILD_SECRETS_HASH=<hash>"))
	script := "cd " + work + " && set -a && source /artifacts/build-time.env && set +a && export DOCKER_CONFIG=/root/.docker && DOCKER_BUILDKIT=1 docker build  --network host -f " + dockerfile + " --progress plain -t " + image + " --build-arg " + strings.Join(args, " --build-arg ") + " " + work
	if !write(buildFile, script) {
		return errors.New("cannot write Nixpacks build script")
	}
	run("cat " + buildFile)
	if run("bash "+buildFile).ExitCode != 0 {
		return errors.New("Nixpacks build failed")
	}
	run("rm " + configFile)
	return nil
}

// Preserve the provider's variable order. Repository-only values must be
// passed to Docker as arguments and never sourced by the helper shell.
func nixConfig(raw string, overrides [][2]string) (string, []string, error) {
	var plan struct {
		Providers json.RawMessage `json:"providers"`
		Variables json.RawMessage `json:"variables"`
		Phases    struct {
			Setup struct {
				Nix []string `json:"nixPkgs"`
				Apt []string `json:"aptPkgs"`
			} `json:"setup"`
			Install json.RawMessage `json:"install,omitempty"`
			Build   json.RawMessage `json:"build,omitempty"`
		} `json:"phases"`
		Start json.RawMessage `json:"start"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&plan); err != nil {
		return "", nil, err
	}
	setup := &plan.Phases.Setup
	for _, pkg := range []string{"curl", "wget"} {
		if !slices.Contains(setup.Apt, pkg) {
			setup.Apt = append(setup.Apt, pkg)
		}
	}
	decoder = json.NewDecoder(bytes.NewReader(plan.Variables))
	if tok, err := decoder.Token(); err != nil || tok != json.Delim('{') {
		return "", nil, errors.New("invalid Nixpacks variables")
	}
	var keys, extra []string
	values := map[string]string{}
	for decoder.More() {
		tok, err := decoder.Token()
		key, ok := tok.(string)
		var value string
		if err != nil || !ok || !nixKey.MatchString(key) || decoder.Decode(&value) != nil {
			return "", nil, errors.New("invalid Nixpacks plan variable")
		}
		if _, exists := values[key]; !exists {
			keys = append(keys, key)
		}
		values[key] = value
	}
	team := make(map[string]bool, len(overrides))
	for _, v := range overrides {
		team[v[0]] = true
		if _, exists := values[v[0]]; !exists {
			keys = append(keys, v[0])
		}
		values[v[0]] = v[1]
	}
	var pairs []string
	for _, key := range keys {
		val, _ := json.Marshal(values[key])
		pairs = append(pairs, "\""+key+"\":"+string(val))
		if !strings.HasPrefix(key, "COOLIFY_") && !strings.HasPrefix(key, "SERVICE_") && !team[key] {
			extra = append(extra, quote(key+"="+values[key]))
		}
	}
	plan.Variables = json.RawMessage("{" + strings.Join(pairs, ",") + "}")
	data, err := json.MarshalIndent(plan, "", "    ")
	return strings.ReplaceAll(string(data), "/", `\/`), extra, err
}

func (f helperInput) nixRuntime() string {
	if f.Application.Pack != "nixpacks" {
		return ""
	}
	var lines strings.Builder
	for _, v := range f.Application.Variables {
		if v.Runtime && !v.Preview {
			lines.WriteString(v.Key + "=\"" + v.Value + "\"\n")
		}
	}
	return lines.String()
}
