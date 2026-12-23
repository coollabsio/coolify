package deployment

import (
	"errors"
	"fmt"
	"strings"

	"app/internal/golden"
)

const maxComposeBytes = 5 * 1024 * 1024

// PlanDockerCompose reads a single-service Compose file from the checkout.
// Fork previews must instead read the trusted base branch.
func PlanDockerCompose(fixture map[string]any, pins string) golden.Transcript {
	return plan(fixture, func(f helperInput, t *golden.Transport) error {
		a := f.Application
		if a.Pack != "dockercompose" || f.Deployment.PR != 0 || a.Settings.Builder || a.Build != "" || a.Start != "" ||
			!composeLocation.MatchString(a.ComposeLocation) {
			return errors.New("unsupported Compose input")
		}
		commit, err := f.checkout(t, pins)
		if err != nil {
			return err
		}

		helper := func(script string) golden.Reply {
			cmd := "docker exec " + f.Deployment.UUID + " bash -c " + quote(script)
			if f.Server.User != "root" {
				cmd = "sudo " + cmd
			}
			return t.Call(golden.Call{Via: "batch", Host: f.Server.Name, Script: cmd})
		}
		root := "/artifacts/" + f.Deployment.UUID
		file := f.workDir() + a.ComposeLocation
		read := strings.Join([]string{
			"file=" + quote(file) + "; root=" + quote(root) + ";",
			`if [ -L "$file" ]; then echo __COOLIFY_COMPOSE_SYMLINK__;`,
			`elif [ ! -f "$file" ]; then echo __COOLIFY_COMPOSE_NOT_FOUND__;`,
			`else case "$(realpath "$file")" in`,
			fmt.Sprintf(`"$root"/*) if [ "$(stat -c %%s "$file")" -gt %d ]; then echo __COOLIFY_COMPOSE_TOO_LARGE__; else cat "$file"; fi ;;`, maxComposeBytes),
			`*) echo __COOLIFY_COMPOSE_SYMLINK__ ;; esac; fi`,
		}, " ")
		result := helper(read)
		if result.ExitCode != 0 || len(result.Stdout) > maxComposeBytes || strings.HasPrefix(result.Stdout, "__COOLIFY_COMPOSE_") {
			return errors.New("cannot read Compose file from checkout")
		}
		name, image, command, err := parseSimpleCompose(result.Stdout)
		if err != nil {
			return err
		}
		if !a.Settings.Preserve && helper("rm -fr "+root+"/.git").ExitCode != 0 {
			return errors.New("cannot remove Git metadata")
		}
		return f.deployComposeService(t, commit, name, image, command)
	})
}
