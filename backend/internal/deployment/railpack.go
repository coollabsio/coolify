package deployment

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/golden"
)

const railpackPackages = "RAILPACK_DEPLOY_APT_PACKAGES=... curl wget"

// PlanRailpack records a first deployment from a public repository with
// default build settings and an optional repository railpack.json.
func PlanRailpack(fixture map[string]any, pins string, cacheKey []byte) golden.Transcript {
	return plan(fixture, func(f helperInput, t *golden.Transport) error {
		a := f.Application
		if a.Pack != "railpack" || f.Deployment.PR != 0 || a.Settings.Builder || len(a.Variables) != 0 || len(cacheKey) == 0 ||
			a.BuildOptions != "" || a.Image != "" || !regexp.MustCompile(`^https://[a-zA-Z0-9.-]+$`).MatchString(a.Domains) {
			return errors.New("unsupported Railpack build")
		}
		commit, err := f.checkout(t, pins)
		if err != nil {
			return err
		}
		f.makeDirectories(t)
		if err := f.railpackBuild(t, commit, cacheKey); err != nil {
			f.saveConfig(t, commit)
			sudo := ""
			if f.Server.User != "root" {
				sudo = "sudo "
			}
			for _, cmd := range []string{"docker stop --time=30 " + quote(f.Deployment.UUID), removeHelper(a.UUID + "-" + t.Now.Format("20060102T150405"))} {
				t.Call(golden.Call{Via: "batch", Host: f.Server.Name, Script: sudo + cmd})
			}
			return errors.New("failed: Deployment failed. Removing the new version of your application.")
		}
		return f.afterBuild(t, commit)
	})
}

func (f helperInput) railpackBuild(t *golden.Transport, commit string, cacheKey []byte) error {
	root := "/artifacts/" + f.Deployment.UUID
	work := f.workDir()
	sudo := ""
	if f.Server.User != "root" {
		sudo = "sudo "
	}
	helper := func(script string) golden.Reply {
		return t.Call(golden.Call{Via: "batch", Host: f.Server.Name, Script: sudo + "docker exec " + f.Deployment.UUID + " bash -c " + quote(script)})
	}
	const envFile = "/artifacts/build-time.env"
	if helper(writeEncoded(envFile, "")).ExitCode != 0 {
		return errors.New("cannot write Railpack build environment")
	}
	t.WriteFile("helper", envFile, f.simpleBuildEnv())
	if !f.BuildKit || strings.TrimSpace(helper("DOCKER_CONFIG=/root/.docker docker buildx version >/dev/null 2>&1 && echo available || echo not-available").Stdout) != "available" {
		return errors.New("missing buildx")
	}
	config, err := railpackConfig(t, helper, root, work)
	if err != nil {
		return err
	}
	a := f.Application
	variables := []string{
		railpackPackages,
		"COOLIFY_URL=" + a.Domains,
		"COOLIFY_FQDN=" + strings.TrimPrefix(a.Domains, "https://"),
		"COOLIFY_BRANCH=" + a.Branch,
		"COOLIFY_RESOURCE_UUID=" + a.UUID,
	}
	prepare := "railpack prepare"
	for _, v := range variables {
		prepare += " --env " + quote(v)
	}
	if config != "" {
		prepare += " --config-file " + quote(config)
	}
	if helper(prepare+" --plan-out /artifacts/railpack-plan.json "+work).ExitCode != 0 {
		return errors.New("Railpack preparation failed")
	}
	helper("cat /artifacts/railpack-plan.json")
	const buildFile = "/artifacts/build.sh"
	if helper(writeEncoded(buildFile, "")).ExitCode != 0 {
		return errors.New("cannot write Railpack build script")
	}
	t.WriteFile("helper", buildFile, railpackScript(work, a.UUID, commit, variables, cacheKey))
	helper("cat " + buildFile)
	if helper("bash "+buildFile).ExitCode != 0 {
		return errors.New("Railpack build failed")
	}
	return nil
}

func railpackConfig(t *golden.Transport, helper func(string) golden.Reply, root, work string) (string, error) {
	path := work + "/railpack.json"
	check := helper(fmt.Sprintf(`if [ ! -f %[1]s ]; then echo missing; else case "$(realpath %[1]s)" in "$(realpath %[2]s)"/*) echo exists ;; *) echo outside ;; esac; fi`, path, root))
	if check.ExitCode != 0 {
		return "", errors.New("cannot resolve Railpack configuration")
	}
	switch strings.TrimSpace(check.Stdout) {
	case "missing", "":
		return "", nil
	case "exists":
	default:
		return "", errors.New("Railpack configuration outside repository")
	}
	var config map[string]any
	reply := helper("cat " + path)
	if reply.ExitCode != 0 || json.Unmarshal([]byte(reply.Stdout), &config) != nil || config == nil {
		return "", errors.New("invalid Railpack configuration")
	}
	if len(config) == 0 {
		return "", nil
	}
	deploy, _ := config["deploy"].(map[string]any)
	if packages, ok := deploy["aptPackages"].([]any); ok {
		for _, pkg := range []string{"curl", "wget"} {
			if !slices.Contains(packages, any(pkg)) {
				packages = append(packages, pkg)
			}
		}
		deploy["aptPackages"] = packages
	}
	// PHP appends the schema after the repository's existing settings.
	content, err := json.MarshalIndent(config, "", "    ")
	if err != nil {
		return "", err
	}
	text := string(content)
	if _, ok := config["$schema"]; !ok {
		text = strings.TrimSuffix(text, "\n}") + ",\n    \"$schema\": \"https://schema.railpack.com\"\n}"
	}
	const relative = ".coolify/railpack.generated.json"
	target := work + "/" + relative
	dir := work + "/.coolify"
	if helper("if [ -L "+dir+" ]; then rm -f "+dir+"; fi; mkdir -p "+dir).ExitCode != 0 ||
		helper("rm -f "+target+" && "+writeEncoded(target, "")).ExitCode != 0 {
		return "", errors.New("cannot write Railpack configuration")
	}
	t.WriteFile("helper", target, text)
	return relative, nil
}

func railpackScript(work, id, commit string, variables []string, key []byte) string {
	ordered := slices.Clone(variables)
	slices.Sort(ordered)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(strings.Join(ordered, "|")))
	args := " --build-arg cache-key=" + quote(id) + fmt.Sprintf(" --build-arg secrets-hash=%x", mac.Sum(nil))
	for _, variable := range variables {
		name, _, _ := strings.Cut(variable, "=")
		args += " --secret " + quote("id="+name+",env="+name)
	}
	// Hold a shared lock during builds. Serialize bootstrap and only stop
	// the builder if no other job still holds a shared lock.
	const frontend = `ghcr.io/railwayapp/railpack-frontend:v${RAILPACK_VERSION:-$(railpack --version | cut -d " " -f 3)}`
	return "DOCKER_CONFIG=/root/.docker docker buildx create --name coolify-railpack --driver docker-container 2>/dev/null || true\n" +
		"exec 9>/root/.docker/buildx/coolify-railpack.lock; if flock -s 9; then :; else exit $?; fi; " +
		"exec 8>/root/.docker/buildx/coolify-railpack-bootstrap.lock; flock -x 8; " +
		"DOCKER_CONFIG=/root/.docker docker buildx inspect --bootstrap coolify-railpack >/dev/null 2>&1; flock -u 8; " +
		"(cd " + work + " && set -a && source /artifacts/build-time.env && set +a && export DOCKER_CONFIG=/root/.docker && " +
		"env " + quote(railpackPackages) + " DOCKER_CONFIG=/root/.docker docker buildx build --builder coolify-railpack  --network host " +
		"--build-arg BUILDKIT_SYNTAX=\"" + frontend + "\"" + args +
		" -f /artifacts/railpack-plan.json --progress plain --load -t " + id + ":" + commit + " " + work + "); status=$?; " +
		"if flock -n -x 9; then DOCKER_CONFIG=/root/.docker docker buildx stop coolify-railpack >/dev/null 2>&1; fi; exit $status"
}
