package serversetup

import (
	"context"
	"encoding/base64"
	"strings"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/dbstart/certs"
	"app/internal/remote"
	"app/models"
)

// Refusal is an exception with a text for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// family is the name that stands for a group of systems.
func family(system string) string {
	for _, name := range []string{"debian", "rhel", "sles", "arch", "alpine"} {
		if strings.Contains(system, name) {
			return name
		}
	}
	return ""
}

func install(manager string, tools ...string) (commands []string) {
	for _, tool := range tools {
		name, value, found := strings.Cut(tool, ":")
		if !found {
			value = name
		}
		commands = append(commands, "command -v "+name+" >/dev/null || "+manager+" "+value)
	}
	return commands
}

// InstallCommands is InstallPrerequisites. The commands run in the background.
func (s Setup) InstallCommands(ctx context.Context) error {
	system, err := s.System(ctx)
	if err != nil {
		return err
	}
	commands := []string{"echo 'Installing Prerequisites...'"}
	switch family(system) {
	case "debian":
		commands = append(append(commands, "apt-get update -y"), install("apt install -y", "curl", "wget", "git", "jq")...)
	case "rhel":
		// Minimal Amazon Linux images have no xargs.
		commands = append(commands, install("dnf install -y", "curl", "wget", "git", "jq", "xargs:findutils")...)
	case "sles":
		commands = append(append(commands, "zypper update -y"), install("zypper install -y", "curl", "wget", "git", "jq")...)
	case "arch":
		// -Syu upgrades the system, because Arch Linux does not support partial upgrades.
		commands = []string{"echo 'Installing Prerequisites for Arch Linux...'", "pacman -Syu --noconfirm --needed curl wget git jq"}
	case "alpine":
		commands = append([]string{"echo 'Installing Prerequisites for Alpine Linux...'", `sed -i '/^#.*\/community/s/^#//' /etc/apk/repositories 2>/dev/null || true`, "apk update"},
			install("apk add", "bash", "curl", "wget", "git", "jq")...)
	default:
		return Refusal("Server OS type is not supported for automated installation. Please install prerequisites manually.")
	}
	return s.start(ctx, append(commands, "echo 'Prerequisites installed successfully.'"))
}

func (s Setup) start(ctx context.Context, commands []string) error {
	return s.Env.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		id, err := activity.Start(u, s.Server.Server, commands, activity.Options{})
		if err == nil && s.Started != nil {
			s.Started(id)
		}
		return err
	})
}

const daemonConfig = `{
            "log-driver": "json-file",
            "log-opts": {
              "max-size": "10m",
              "max-file": "3"
            }
          }`

// InstallDocker is the action of the same name. The commands run in the background.
func (s Setup) InstallDocker(ctx context.Context) error {
	system, err := s.System(ctx)
	if err != nil {
		return err
	}
	name := family(system)
	if name == "" {
		return Refusal(`Server OS type is not supported for automated installation. Please install Docker manually before continuing: <a target="_blank" class="underline" href="https://coolify.io/docs/installation#manually">documentation</a>.`)
	}
	err = s.Env.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		ca, err := certs.CreateAuthority(u, s.Server.ID)
		if err != nil {
			return err
		}
		if ca != nil {
			if _, err := activity.Start(u, s.Server.Server, certs.CACommands(ca.Certificate), activity.Options{}); err != nil {
				return err
			}
			if err := u.Commit(); err != nil {
				return err
			}
		}
		found, err := models.Exists[models.StandaloneDocker](u.Ctx, "server_id=$1", s.Server.ID)
		if err != nil || found || s.Server.ID == 0 {
			return err
		}
		_, err = models.Create[models.StandaloneDocker](u.Ctx, apiwrite.M("name", "coolify", "network", "coolify", "server_id", s.Server.ID))
		return err
	})
	if err != nil {
		return err
	}
	if config.Get().Local() && s.Server.ID == 0 { // The machine of a developer keeps its Docker.
		return s.start(ctx, []string{
			"echo 'Installing Docker Engine...'",
			"echo 'Configuring Docker Engine (merging existing configuration with the required)...'",
			"sleep 4",
			"echo 'Restarting Docker Engine...'",
			"ls -l /tmp",
		})
	}
	config := base64.StdEncoding.EncodeToString([]byte(daemonConfig))
	commands := []string{
		"echo 'Installing Docker Engine...'",
		dockerInstall[name],
		"echo 'Configuring Docker Engine (merging existing configuration with the required)...'",
		`test -s /etc/docker/daemon.json && cp /etc/docker/daemon.json "/etc/docker/daemon.json.original-$(date +"%Y%m%d-%H%M%S")"`,
		"test ! -s /etc/docker/daemon.json && echo '" + config + "' | base64 -d | tee /etc/docker/daemon.json > /dev/null",
		"echo '" + config + "' | base64 -d | tee /etc/docker/daemon.json.coolify > /dev/null",
		"jq . /etc/docker/daemon.json.coolify | tee /etc/docker/daemon.json.coolify.pretty > /dev/null",
		"mv /etc/docker/daemon.json.coolify.pretty /etc/docker/daemon.json.coolify",
		"jq -s '.[0] * .[1]' /etc/docker/daemon.json.coolify /etc/docker/daemon.json | tee /etc/docker/daemon.json.appended > /dev/null",
		"mv /etc/docker/daemon.json.appended /etc/docker/daemon.json",
		"echo 'Restarting Docker Engine...'",
	}
	if name == "alpine" {
		commands = append(commands, "rc-update add docker default", "rc-service docker restart")
	} else {
		commands = append(commands, "systemctl enable docker >/dev/null 2>&1 || true", "systemctl restart docker")
	}
	if s.Server.IsSwarm() {
		commands = append(commands, "docker network create --attachable --driver overlay coolify-overlay >/dev/null 2>&1 || true")
	} else {
		commands = append(commands, remote.NetworkEnsureCommand("coolify"), "echo 'Done!'")
	}
	return s.start(ctx, commands)
}
