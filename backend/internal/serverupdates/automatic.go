package serverupdates

import (
	"context"
	"regexp"
	"strings"

	"app/internal/remote"
	"app/internal/serverstate"
)

const aptLogFile = "/var/log/unattended-upgrades/unattended-upgrades.log"

// ValidTime tells whether a text is a time in the format HH:MM.
func ValidTime(time string) bool { return validTime.MatchString(time) }

// Configure is ConfigureAutomaticSecurityUpdates::handle() for a package manager that Automatic accepts and a valid time.
func Configure(ctx context.Context, env *serverstate.Env, server *serverstate.Server, manager any, enabled bool, time string) error {
	var commands []string
	switch {
	case manager == "apt" && enabled:
		commands = aptEnable(time)
	case manager == "apt":
		commands = []string{"rm -f " + aptConfigFile + " " + aptTimerDirectory + "/coolify.conf " + aptServiceDirectory + "/coolify.conf", "systemctl daemon-reload"}
	case enabled:
		commands = dnfEnable(time)
	default:
		commands = []string{"sh -c 'set -e; " + dnfTimer + "if [ -e /usr/lib/systemd/system/$t ]; then systemctl disable --now $t; fi; " +
			"rm -f /etc/systemd/system/$t.d/coolify.conf; systemctl daemon-reload'"}
	}
	_, err := env.Remote.Run(ctx, server.Server, commands, remote.Opts{})
	return err
}

// LogCommand prints the timers, the journal of the update service and, for apt, the log of unattended-upgrades.
func LogCommand(manager any) string {
	if manager == "apt" {
		return `sh -c 'echo "== Timers =="; systemctl list-timers --all --no-pager apt-daily.timer apt-daily-upgrade.timer 2>&1; ` +
			`echo; echo "== apt-daily-upgrade.service (last 50 lines) =="; journalctl -u apt-daily-upgrade.service -n 50 --no-pager -o short-iso 2>&1; ` +
			`echo; echo "== ` + aptLogFile + ` (last 150 lines) =="; tail -n 150 ` + aptLogFile + ` 2>&1; exit 0'`
	}
	return "sh -c '" + dnfTimer + `s=${t%.timer}.service; echo "== Timer =="; systemctl list-timers --all --no-pager $t 2>&1; ` +
		`echo; echo "== $s (last 200 lines) =="; journalctl -u $s -n 200 --no-pager -o short-iso 2>&1; exit 0'`
}

var packageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+:-]*\n?$`)

// ValidPackage tells whether a name has only characters of package names, so a shell or an option parser cannot misread it.
func ValidPackage(name string) bool { return packageName.MatchString(name) }

// FullUpgradeOnly tells whether the package manager cannot update single packages.
func FullUpgradeOnly(manager any) bool { return manager == "pacman" }

// UpgradeCommands is UpdatePackage::commands(). They never wait for input. No packages means all packages. It returns nil
// for a package manager that is not supported.
func UpgradeCommands(manager any, packages []string) []string {
	quoted := make([]string, len(packages))
	for i, name := range packages {
		quoted[i] = remote.Quote(name)
	}
	names := strings.Join(quoted, " ")
	pick := func(all, some string) string {
		if len(packages) == 0 {
			return all
		}
		return some + " " + names
	}
	const apt = "env DEBIAN_FRONTEND=noninteractive apt-get -y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "
	switch manager {
	case "apt":
		return []string{"env DEBIAN_FRONTEND=noninteractive apt-get update -qq", apt + pick("--with-new-pkgs upgrade", "install --only-upgrade")}
	case "dnf":
		return []string{pick("dnf upgrade -y", "dnf upgrade -y")}
	case "zypper":
		return []string{pick("zypper --non-interactive update", "zypper --non-interactive update")}
	case "pacman":
		if len(packages) == 0 {
			return []string{"pacman -Syu --noconfirm"}
		}
	case "apk":
		return []string{"apk update", pick("apk upgrade", "apk upgrade")}
	}
	return nil
}

// CleanupCommands is RemoveUnusedPackages::commands(). dnf autoremove keeps old kernels, so they have their own command. It
// returns nil for a package manager that is not supported.
func CleanupCommands(manager any) []string {
	switch manager {
	case "apt":
		return []string{"env DEBIAN_FRONTEND=noninteractive apt-get -y autoremove"}
	case "dnf":
		return []string{"dnf autoremove -y", "sh -c 'dnf remove -y --oldinstallonly || true'"}
	case "zypper":
		return []string{"zypper --non-interactive purge-kernels"}
	}
	return nil
}

// RebootCommand reboots a few seconds later, so the SSH command returns before the connection drops. systemd-run runs the
// reboot outside of the SSH session.
const RebootCommand = `sh -c 'if command -v systemd-run >/dev/null 2>&1; then systemd-run --on-active=5 --timer-property=AccuracySec=1s systemctl reboot >/dev/null 2>&1; else nohup sh -c "sleep 5; reboot" >/dev/null 2>&1 </dev/null & fi; echo "REBOOT_SCHEDULED $(cat /proc/sys/kernel/random/boot_id 2>/dev/null)"'`
