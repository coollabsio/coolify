package serverupdates

import (
	"context"
	"encoding/base64"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
)

// Automatic tells whether Coolify can turn on automatic security updates for a package manager.
func Automatic(manager any) bool { return manager == "apt" || manager == "dnf" }

var (
	validTime = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d\n?$`)
	aptLine   = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})\S* (\w+) (.*)$`)
)

const (
	aptConfigFile       = "/etc/apt/apt.conf.d/52coolify-unattended-upgrades"
	aptTimerDirectory   = "/etc/systemd/system/apt-daily-upgrade.timer.d"
	aptServiceDirectory = "/etc/systemd/system/apt-daily-upgrade.service.d"
	dnfConfigFile       = "/etc/dnf/automatic.conf"
	// dnfTimer sets $t to the timer unit of the installed dnf-automatic, for dnf5 or dnf4.
	dnfTimer = "t=dnf-automatic.timer; if [ -e /usr/lib/systemd/system/dnf5-automatic.timer ]; then t=dnf5-automatic.timer; fi; "

	aptConfig = `// Managed by Coolify: install security updates only.
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
#clear Unattended-Upgrade::Allowed-Origins;
#clear Unattended-Upgrade::Origins-Pattern;
Unattended-Upgrade::Origins-Pattern {
    "origin=Debian,codename=${distro_codename}-security,label=Debian-Security";
    "origin=Debian,codename=${distro_codename},label=Debian-Security";
    "origin=Ubuntu,archive=${distro_codename}-security";
    "origin=UbuntuESMApps,archive=${distro_codename}-apps-security";
    "origin=UbuntuESM,archive=${distro_codename}-infra-security";
};
`
	// The "-" keeps the run going with the old package lists when the refresh fails.
	aptService = "[Service]\nExecStartPre=-/usr/bin/apt-get -qq update\n"
)

func encoded(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }

func timer(time string) string {
	return encoded("[Timer]\nOnCalendar=\nOnCalendar=*-*-* " + time + "\nRandomizedDelaySec=0\n")
}

// EnsureConfigured turns the automatic security updates on again when the server does not have their configuration, for
// example after a rebuild.
func EnsureConfigured(ctx context.Context, env *serverstate.Env, server *serverstate.Server, manager any, time string) error {
	if !Automatic(manager) || !validTime.MatchString(time) {
		return nil
	}
	check, enable := dnfCheck(time), dnfEnable(time)
	if manager == "apt" {
		check, enable = aptCheck(time), aptEnable(time)
	}
	state, err := env.Remote.Run(ctx, server.Server, []string{check}, remote.Opts{IgnoreErrors: true})
	if err != nil || strings.Contains(state.Text, "CONFIGURED=yes") {
		return err
	}
	_, err = env.Remote.Run(ctx, server.Server, enable, remote.Opts{})
	return err
}

func aptCheck(time string) string {
	return "sh -c 'if command -v unattended-upgrade >/dev/null 2>&1" +
		" && echo " + encoded(aptConfig) + " | base64 -d | cmp -s - " + aptConfigFile +
		" && echo " + timer(time) + " | base64 -d | cmp -s - " + aptTimerDirectory + "/coolify.conf" +
		" && echo " + encoded(aptService) + " | base64 -d | cmp -s - " + aptServiceDirectory + "/coolify.conf" +
		" && systemctl is-enabled --quiet apt-daily.timer && systemctl is-enabled --quiet apt-daily-upgrade.timer; then echo CONFIGURED=yes; else echo CONFIGURED=no; fi'"
}

func aptEnable(time string) []string {
	timerFile, serviceFile := aptTimerDirectory+"/coolify.conf", aptServiceDirectory+"/coolify.conf"
	write := func(content, file string) string {
		return "echo '" + content + "' | base64 -d | tee " + file + " > /dev/null"
	}
	return []string{
		"sh -c 'command -v unattended-upgrade >/dev/null 2>&1 || { apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y unattended-upgrades; }'",
		"mkdir -p " + aptTimerDirectory + " " + aptServiceDirectory,
		write(encoded(aptConfig), aptConfigFile),
		write(timer(time), timerFile),
		write(encoded(aptService), serviceFile),
		"chmod 644 " + aptConfigFile + " " + timerFile + " " + serviceFile,
		"systemctl daemon-reload",
		"systemctl enable --now apt-daily.timer apt-daily-upgrade.timer",
	}
}

func dnfCheck(time string) string {
	return "sh -c '" + dnfTimer + `if grep -qx "upgrade_type = security" ` + dnfConfigFile + " 2>/dev/null" +
		` && grep -qx "apply_updates = yes" ` + dnfConfigFile +
		" && echo " + timer(time) + " | base64 -d | cmp -s - /etc/systemd/system/$t.d/coolify.conf" +
		" && systemctl is-enabled --quiet $t; then echo CONFIGURED=yes; else echo CONFIGURED=no; fi'"
}

// dnfEnable writes the settings right below [commands], which works for the full file of dnf4 and the short one of dnf5.
func dnfEnable(time string) []string {
	return []string{
		"dnf install -y dnf-automatic",
		"sh -c 'set -e; f=" + dnfConfigFile + "; touch $f; " +
			`sed -i -E "/^[[:space:]]*(upgrade_type|apply_updates)[[:space:]]*=/d" $f; ` +
			`grep -q "^\[commands\]" $f || printf "\n[commands]\n" >> $f; ` +
			`sed -i -e "/^\[commands\]/a upgrade_type = security" -e "/^\[commands\]/a apply_updates = yes" $f; ` +
			"chmod 644 $f'",
		"sh -c 'set -e; " + dnfTimer + "mkdir -p /etc/systemd/system/$t.d; " +
			"echo " + timer(time) + " | base64 -d > /etc/systemd/system/$t.d/coolify.conf; " +
			"chmod 644 /etc/systemd/system/$t.d/coolify.conf; " +
			"systemctl daemon-reload; systemctl enable --now $t'",
	}
}

// LastRun reads the last finished run of the automatic security updates. It returns nil when there is none.
func LastRun(ctx context.Context, env *serverstate.Env, server *serverstate.Server, manager any) (*apiwrite.Map, error) {
	command, parse := dnfLastRun, dnfRun
	if manager == "apt" {
		command, parse = aptLastRun, aptRun
	}
	out, err := env.Remote.Run(ctx, server.Server, []string{command, rebootCheck}, remote.Opts{})
	if err != nil {
		return nil, err
	}
	run := parse(out.Text)
	if run != nil {
		run.Set("reboot_required", rebootStatus(out.Text))
	}
	return run, nil
}

func newRun(started string, failed bool, packages, problems []string) *apiwrite.Map {
	unique := []any{}
	for _, name := range packages {
		if !slices.Contains(unique, any(name)) {
			unique = append(unique, name)
		}
	}
	texts := []any{}
	for _, problem := range problems {
		texts = append(texts, problem)
	}
	return apiwrite.M("started_at", started, "failed", failed, "packages", unique, "errors", texts)
}

func aptRun(output string) *apiwrite.Map {
	started, finished := "", false
	var packages, problems []string
	for _, line := range lineEnd.Split(output, -1) {
		match := aptLine.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		time, level, message := match[1], match[2], match[3]
		if strings.Contains(message, "Starting unattended upgrades script") {
			started, finished, packages, problems = time, false, nil, nil
			continue
		}
		if started == "" {
			continue
		}
		if level == "ERROR" || level == "CRITICAL" {
			problems = append(problems, message)
			finished = true
		}
		if names, found := strings.CutPrefix(message, "Packages that will be upgraded: "); found {
			packages = append(packages, strings.Fields(names)...)
		}
		// These lines appear only when unattended-upgrades finished its work.
		for _, marker := range []string{"All upgrades installed", "No packages found that can be upgraded unattended", "Installing the upgrades failed"} {
			finished = finished || strings.Contains(message, marker)
		}
	}
	if started == "" || !finished {
		return nil
	}
	return newRun(started, len(problems) > 0, packages, problems)
}

func dnfRun(output string) *apiwrite.Map {
	values := map[string]string{}
	var packages, problems []string
	for _, line := range lineEnd.Split(output, -1) {
		key, value, _ := strings.Cut(line, "=")
		value = phpvalue.Trim(value)
		switch key {
		case "PKG":
			if value != "" && value != "0" {
				packages = append(packages, value)
			}
		case "ERROR":
			if value != "" && value != "0" {
				problems = append(problems, value)
			}
		default:
			values[key] = value
		}
	}
	if values["RUN"] == "" || values["FINISHED"] != "yes" || values["STATE"] != "inactive" && values["STATE"] != "failed" {
		return nil
	}
	failed := values["RESULT"] != "success"
	if !failed {
		problems = nil
	}
	return newRun(values["RUN"], failed, packages, problems)
}
