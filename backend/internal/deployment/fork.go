package deployment

import (
	"errors"
	"io"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"app/internal/golden"
)

var validForkStart = regexp.MustCompile(`^docker compose up(?: (?:-d|--detach|--remove-orphans|--no-build|--force-recreate))*$`)

var errForkServiceFile = errors.New("Compose service reads an external file")

// PlanComposeFork plans public previews that must use the base branch's
// Compose definition. The proposed revision supplies only the build context.
func PlanComposeFork(fixture map[string]any, pins string) golden.Transcript {
	return plan(fixture, func(f helperInput, t *golden.Transport) error {
		a, d := f.Application, f.Deployment
		if a.Pack != "dockercompose" || d.PR <= 0 || f.Preview.SameRepository || !a.Settings.Preview || !a.Settings.Public ||
			a.Settings.Builder || f.Server.User != "root" || a.Build != "" || (a.Start != "" && !validForkStart.MatchString(a.Start)) {
			return errors.New("unsupported fork Compose deployment")
		}
		path := strings.TrimPrefix(strings.TrimSuffix(a.BaseDirectory, "/")+a.ComposeLocation, "/")
		for _, part := range strings.Split(path, "/") {
			if !identifier.MatchString(part) {
				return errors.New("invalid Compose file path")
			}
		}
		commit, err := f.checkout(t, pins)
		if err != nil {
			return err
		}
		call := func(cmd string) golden.Reply {
			return t.Call(golden.Call{Via: "batch", Host: f.Server.Name, Script: cmd})
		}
		call("git ls-remote -- " + quote(a.Repository) + " " + quote("refs/heads/"+a.Branch))
		blob := call(f.baseComposeRead(path))
		call("rm -rf /tmp/<checkout>")
		if blob.ExitCode != 0 || len(blob.Stdout) > maxComposeBytes || strings.HasPrefix(blob.Stdout, "__COOLIFY_COMPOSE_") {
			return errors.New("cannot read base Compose file")
		}
		name, image, command, err := parseSimpleCompose(blob.Stdout)
		if errors.Is(err, errForkServiceFile) {
			call("docker stop --time=30 " + quote(d.UUID))
			return errors.New("failed: " + strings.Repeat("=", 40))
		}
		if err != nil {
			return err
		}
		if !a.Settings.Preserve {
			call("docker exec " + d.UUID + " bash -c " + quote("rm -fr /artifacts/"+d.UUID+"/.git"))
		}
		return f.deployComposeService(t, commit, name, image, command)
	})
}

// Model Application::composeFileReadCommands. The normalized checkout
// placeholder is an inert part of the golden transport. Only a regular Git
// blob, including one in a submodule, can supply the Compose file.
func (f helperInput) baseComposeRead(path string) string {
	const checkout = "/tmp/<checkout>/checkout"
	a := f.Application
	clone := "git clone --quiet --filter=blob:none --depth=1 --recurse-submodules --shallow-submodules --no-checkout -b " + quote(a.Branch) + " -- " + quote(a.Repository) + " " + quote(checkout)
	submodule := `git ls-files -s | while read -r mode object stage path; do if [ "$mode" = 160000 ]; then case ` + quote(path) + ` in "$path"/*) git submodule update --init --recursive --depth=1 -- "$path" >/dev/null || exit 1 ;; esac; fi; done`
	enter := `while sub=$(git ls-tree -r HEAD | while read -r mode type object path; do if [ "$mode" = 160000 ]; then case "$file" in "$path"/*) echo "$path"; break ;; esac; fi; done) && [ -n "$sub" ]; do { cd "$sub" && [ -e .git ]; } || { echo "The Git submodule $sub is not checked out." >&2; exit 1; }; file="${file#"$sub"/}"; done;`
	blob := strings.Join([]string{
		"file=" + quote(path) + ";", enter,
		`git ls-tree HEAD -- "$file" | { read -r mode type object path; case "$mode" in 100644|100755) ;;`,
		`120000) echo 'The Docker Compose file is a symbolic link.' >&2; exit 1 ;; *) echo 'No such file' >&2; exit 1 ;; esac;`,
		`if [ "$(git cat-file -s "$object" </dev/null)" -gt 5242880 ]; then echo '__COOLIFY_COMPOSE_TOO_LARGE__'; else git cat-file blob "$object" </dev/null; fi; }`,
	}, " ")
	script := strings.Join([]string{
		"cd /tmp/<checkout> || exit 1; exec 3>&1; exec >&2",
		"export GIT_LFS_SKIP_SMUDGE=1", clone, "cd " + quote(checkout), "git read-tree HEAD", submodule,
		"cd " + checkout, "exec >&3 3>&-", "{ " + blob + "; }",
	}, " && ")
	return "mkdir -m 700 /tmp/<checkout>\nsh -c " + quote(script)
}

// Restrict the offline plan to the single-service image configuration.
// Distinguish external file references from an unsupported document so
// only the former generate the fork rejection and job cleanup.
func parseSimpleCompose(content string) (name, image, command string, err error) {
	var doc struct {
		Services map[string]struct {
			Image     string
			Command   string
			Extends   *struct{ File, Service string }
			LabelFile any `yaml:"label_file"`
		}
	}
	invalid := errors.New("unsupported Compose service definition")
	if len(content) > maxComposeBytes {
		return "", "", "", invalid
	}
	decoder := yaml.NewDecoder(strings.NewReader(content))
	decoder.KnownFields(true)
	if decoder.Decode(&doc) != nil || len(doc.Services) != 1 || decoder.Decode(new(any)) != io.EOF {
		return "", "", "", invalid
	}
	for service, spec := range doc.Services {
		if spec.LabelFile != nil || (spec.Extends != nil && spec.Extends.File != "") {
			return "", "", "", errForkServiceFile
		}
		if spec.Extends != nil || !identifier.MatchString(service) || !cacheImagePattern.MatchString(spec.Image) || !simpleCommand.MatchString(spec.Command) {
			return "", "", "", invalid
		}
		return service, spec.Image, spec.Command, nil
	}
	return "", "", "", invalid
}

var simpleCommand = regexp.MustCompile(`^[A-Za-z0-9._/ -]*$`)
