// Package serverupdates looks for package updates on a server and keeps its automatic security updates configured. It
// ports App\Actions\Server\CheckUpdates, CheckAutomaticSecurityUpdatesRun and ConfigureAutomaticSecurityUpdates.
package serverupdates

import (
	"context"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/containerstatus"
	"app/internal/remote"
	"app/internal/serverstate"
)

// ErrRunInPHP means that the output of zypper is not XML. PHP saves the text of its XML parser.
var ErrRunInPHP = errors.New("PHP reports this parser error")

const notReady = "Server is not reachable or not ready."

type checker struct {
	ctx    context.Context
	env    *serverstate.Env
	server *serverstate.Server
	err    error // The first command that failed.
}

// run reports a failed command in c.err. After one, the next commands do not run.
func (c *checker) run(command string) string {
	if c.err != nil {
		return ""
	}
	var out remote.Output
	out, c.err = c.env.Remote.Run(c.ctx, c.server.Server, []string{command}, remote.Opts{})
	return out.Text
}

// try gives "" for a failed command.
func (c *checker) try(command string) string {
	if c.err != nil {
		return ""
	}
	out, err := c.env.Remote.Run(c.ctx, c.server.Server, []string{command}, remote.Opts{IgnoreErrors: true})
	c.err = err
	return out.Text
}

// Check is CheckUpdates. A failed check is a result with an error key. err means that the check could not run at all.
func Check(ctx context.Context, env *serverstate.Env, server *serverstate.Server) (*apiwrite.Map, error) {
	problem, err := env.ValidateConnection(ctx, server)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		if err := containerstatus.MarkExited(ctx, env, server.ID); err != nil {
			return nil, err
		}
	}
	if problem != "" || !env.Functional(server) {
		return apiwrite.M("error", notReady), nil
	}
	c := &checker{ctx: ctx, env: env, server: server}
	id := "unknown"
	var manager any
	if release := c.run("cat /etc/os-release"); c.err == nil {
		id = osID(release)
		manager = packageManager(id)
	}
	out, err := c.updates(manager)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, errXML):
		return nil, ErrRunInPHP
	case err != nil:
		return apiwrite.M("osId", id, "package_manager", manager, "error", err.Error()), nil
	case out == nil:
		return apiwrite.M("osId", id, "error", "Unsupported package manager", "package_manager", nil), nil
	}
	out.Set("reboot_required", rebootStatus(c.try(rebootCheck)))
	out.Set("kernels", parseKernels(c.try(kernelsCommand)))
	if id == "amzn" {
		out.Set("newer_release", newerAmazonLinux(c.try(amazonLinuxRelease)))
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if c.err != nil {
		return apiwrite.M("osId", id, "package_manager", manager, "error", c.err.Error()), nil
	}
	out.Set("osId", id)
	out.Set("package_manager", manager)
	return out, nil
}

func osID(release string) (id string) {
	for line := range strings.SplitSeq(release, "\n") {
		if value, found := strings.CutPrefix(line, "ID="); found {
			id = strings.Trim(value, `"`)
		}
	}
	return id
}

func packageManager(id string) any {
	switch id {
	case "manjaro", "manjaro-arm", "endeavouros", "arch":
		return "pacman"
	case "alpine":
		return "apk"
	case "pop", "linuxmint", "zorin", "ubuntu", "debian", "raspbian":
		return "apt"
	case "fedora-asahi-remix", "centos", "fedora", "rhel", "ol", "rocky", "almalinux", "amzn":
		return "dnf"
	case "sles", "opensuse-leap", "opensuse-tumbleweed":
		return "zypper"
	}
	return nil
}

// updates returns nil for an unknown package manager.
func (c *checker) updates(manager any) (out *apiwrite.Map, err error) {
	var security []string
	switch manager {
	case "zypper":
		output := c.run("LANG=C zypper -tx list-updates")
		if c.err != nil {
			return nil, c.err
		}
		if out, err = parseZypper(output); err != nil {
			return nil, err
		}
		security = zypperSecurityPackages(c.try(zypperSecurity))
	case "dnf":
		output := c.run(dnfUpgrades)
		out = result(parseDnf(output, c.run(rpmInstalled)))
		security = dnfSecurityPackages(c.try(dnfSecurity))
	case "apt":
		c.run("apt-get update -qq")
		updates := parseApt(c.run("LANG=C apt list --upgradable 2>/dev/null"))
		held, upgrade := c.try(aptHeld), c.try(aptSimulate)
		out = separateHeld(updates, aptHeldPackages(held, upgrade, c.try(aptSimulatePhased)))
	case "pacman":
		out = parsePacman(c.run(pacmanCheck))
	case "apk":
		c.run("apk update -q")
		updates := parseApk(c.run("LANG=C apk list --upgradable 2>/dev/null"))
		out = separateHeld(updates, apkHeldPackages(updates, c.try(apkSimulate)))
	default:
		return nil, c.err
	}
	if c.err != nil {
		return nil, c.err
	}
	addDetails(out, manager.(string), security)
	return out, nil
}
