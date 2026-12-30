package nodesetup

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/remote"
	"app/models"
)

const validatePodman = "command -v podman >/dev/null && command -v systemctl >/dev/null && systemctl is-active --quiet podman.socket && test -S /run/podman/podman.sock && podman info --format json"

var errIncomplete = errors.New("the server inspection returned incomplete information")

// host is what the inspection tells about a server.
type host struct {
	metadata          *apiwrite.Map
	docker, coolifyV4 bool
}

func inspect(ctx context.Context, runner *remote.Runner, node *models.Node) (*host, error) {
	output, err := run(ctx, runner, node, hostCommand(node, script("inspect.sh")), 30*time.Second)
	if err != nil {
		return nil, err
	}
	return readInspection(output)
}

func readInspection(output string) (*host, error) {
	values := map[string]string{}
	for line := range strings.Lines(output) {
		key, value, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "=")
		values[key] = clusternode.Limit(strings.TrimSpace(value), 255)
	}
	for _, key := range []string{"hostname", "os", "arch", "cpus", "memory_bytes", "package_manager", "podman_version"} {
		if values[key] == "" {
			return nil, errIncomplete
		}
	}
	cpus, _ := strconv.ParseInt(values["cpus"], 10, 64)
	memory, _ := strconv.ParseInt(values["memory_bytes"], 10, 64)
	found := &host{docker: values["docker_engine"] == "yes", coolifyV4: values["coolify_v4"] == "yes"}
	found.metadata = apiwrite.M("hostname", values["hostname"], "os", values["os"], "arch", values["arch"], "cpus", cpus, "memory_bytes", memory,
		"package_manager", values["package_manager"], "podman_installed", values["podman_version"] == podmanVersion,
		"docker_engine", found.docker, "coolify_v4", found.coolifyV4)
	return found, nil
}

// checkCallback lets the server open the address where its Sentinel will ask for its assignment.
func checkCallback(ctx context.Context, runner *remote.Runner, node *models.Node, address string) error {
	_, err := run(ctx, runner, node, hostCommand(node, callbackScript(address)), 20*time.Second)
	return err
}

func callbackScript(address string) string {
	return script("callback.sh", "url", remote.Quote(strings.TrimRight(address, "/")+"/api/health"))
}

func prepareScript() string { return script("prepare.sh", "podman", podmanVersion) }

// Prepare installs Podman and the packages for the network. It changes nothing on a server that has them.
func Prepare(ctx context.Context, s *apiwrite.Service, node *models.Node) error {
	_, err := run(ctx, s.Remote, node, hostCommand(node, prepareScript()), 15*time.Minute)
	return err
}

// ValidatePodman stores whether Podman answers. Only the connection of Sentinel decides about is_reachable.
func ValidatePodman(ctx context.Context, s *apiwrite.Service, node *models.Node) error {
	out, err := s.Remote.Run(ctx, clusternode.SSH(node), []string{hostCommand(node, validatePodman)}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return err
	}
	usable := json.Valid([]byte(out.Text))
	const problem = "Podman or its API socket is not available."
	var logs any
	if !usable {
		logs = problem
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if current == nil {
			return errGone
		}
		return models.Update(u.Ctx, current, apiwrite.M("is_usable", usable, "validation_logs", logs))
	})
	if err == nil && !usable {
		return &Failure{"Coolify could not prepare Podman on this server.", problem}
	}
	return err
}
