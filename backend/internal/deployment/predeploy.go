package deployment

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"app/internal/golden"
)

func (f helperInput) preDeploy(t *golden.Transport, pins string) error {
	a, d := f.Application, f.Deployment
	if !a.Settings.Builder || d.PR != 0 || !identifier.MatchString(a.UUID) || a.Pack != "dockerfile" {
		return errors.New("unsupported pre-deployment")
	}
	call := func(server host, script string) golden.Reply {
		if server.User != "root" {
			script = "sudo " + script
		}
		return t.Call(golden.Call{Via: "batch", Host: server.Name, Script: script})
	}
	git, err := gitSetup(t, d.UUID, pins)
	if err != nil {
		return err
	}
	call(f.Builder, "docker exec "+d.UUID+" bash -c "+quote(git))
	if a.PreCommand == "" {
		return nil
	}
	sudo := ""
	if f.Server.User != "root" {
		sudo = "sudo "
	}
	containers := call(f.Server, containerQuery(a.UUID, sudo))
	if containers.ExitCode != 0 {
		return errors.New("cannot list previous containers")
	}
	for _, line := range strings.Split(containers.Stdout, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row struct{ Names, State, Labels string }
		if json.Unmarshal([]byte(line), &row) != nil {
			return errors.New("invalid container response")
		}
		labels := strings.Split(row.Labels, ",")
		if row.State != "running" || !slices.Contains(labels, "coolify.applicationUuid="+a.UUID) || !slices.Contains(labels, "coolify.pullRequestId=0") {
			continue
		}
		if !identifier.MatchString(row.Names) {
			return errors.New("invalid container name")
		}
		cmd := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(a.PreCommand)
		result := call(f.Server, "docker exec "+row.Names+" sh -c "+quote(cmd))
		if result.ExitCode != 0 {
			call(f.Builder, "docker stop --time=30 "+quote(d.UUID))
			call(f.Builder, removeHelper(a.UUID+"-"+t.Now.Format("20060102T150405")))
			return errors.New("failed: Deployment failed. Removing the new version of your application.")
		}
		break
	}
	return nil
}
