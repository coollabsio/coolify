package deploy

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/config"
	"app/internal/dockerconf"
	"app/internal/gitclone"
	"app/internal/remote"
)

const (
	dataDirectory = "/data/coolify"
	// Programs in Go read every file in /etc/ssl/certs, so this file adds the authorities of the server to those of the
	// helper. OpenSSL reads only helperAuthorities.
	hostAuthorities   = "/etc/ssl/certs/coolify-host-ca-certificates.crt"
	helperAuthorities = "/etc/ssl/certs/ca-certificates.crt"
)

// authorityFiles are the system bundles of the supported distributions, in the order that Go checks them.
var authorityFiles = []string{
	"/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt", "/etc/ssl/ca-bundle.pem",
	"/etc/pki/tls/cacert.pem", "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem", "/etc/ssl/cert.pem",
}

// createWorkdir is create_workdir().
func (d *deployment) createWorkdir() {
	folder := command{text: "mkdir -p " + d.configurationDir}
	if d.useBuildServer {
		d.server = d.mainServer
		d.run(append(d.closeDataDirectory(), folder)...)
		d.server = d.buildServer
	}
	d.run(slices.Concat([]command{{text: d.inHelper("mkdir -p " + d.workdir)}}, d.closeDataDirectory(), []command{folder})...)
}

// closeDataDirectory is closeDataDirectoryCommands().
func (d *deployment) closeDataDirectory() []command {
	if d.server.IsNonRoot() {
		return nil
	}
	return []command{{text: "mkdir -p " + dataDirectory + " && chmod 700 " + dataDirectory + " || true", hidden: true}}
}

// authoritiesMount is hostCaBundleMount(): with the authorities of the server, the helper trusts the same registries as
// the Docker daemon.
func (d *deployment) authoritiesMount() string {
	bundle := d.instantWith(d.server, remote.Opts{IgnoreErrors: true, NoSudo: true},
		"for f in "+strings.Join(authorityFiles, " ")+`; do if [ -f "$f" ]; then echo "$f"; break; fi; done`).Text
	if !slices.Contains(authorityFiles, bundle) {
		return ""
	}
	// Unlike -v, --mount does not create a missing source as a directory on the server.
	return " --mount type=bind,source=" + bundle + ",target=" + hostAuthorities + ",readonly"
}

// findDockerConfig is dockerConfigPath(): the registry logins of the SSH user, or of root, where "sudo docker login"
// saves them.
func (d *deployment) findDockerConfig() string {
	candidates := []string{d.serverUserHome + "/.docker/config.json"}
	if d.server.IsNonRoot() {
		candidates = append(candidates, "/root/.docker/config.json")
	}
	for _, path := range candidates {
		if d.instant(d.server, "test -f "+path+" && echo 'OK' || echo 'NOK'").Text == "OK" {
			return path
		}
	}
	return ""
}

var seccompProfile = regexp.MustCompile(`^seccomp[=:](/[A-Za-z0-9._/-]+)$`)

// seccompMounts is seccompProfileMountFlags(): Docker Compose runs in the helper and reads the profiles there.
func seccompMounts(options string) string {
	profiles, _ := dockerconf.RunOptions(options).Get("security_opt").(*php.Array)
	if profiles == nil {
		return ""
	}
	var flags []string
	for _, value := range profiles.Values() {
		profile := seccompProfile.FindStringSubmatch(strings.TrimSuffix(php.String(value), "\n"))
		if profile == nil || strings.Contains(profile[1], "..") {
			continue
		}
		if flag := "--mount " + remote.Quote("type=bind,source="+profile[1]+",target="+profile[1]+",readonly"); !slices.Contains(flags, flag) {
			flags = append(flags, flag)
		}
	}
	return strings.Join(flags, " ")
}

// prepareBuilder is prepare_builder_image(): it starts the helper container.
func (d *deployment) prepareBuilder(first bool) {
	d.checkForCancellation()
	image, err := dockerconf.HelperImage(d.ctx, d.DB, d.Instance.Root)
	d.check(err)
	d.serverUserHome = d.instant(d.server, "echo $HOME").Text
	d.instant(d.server, "mkdir -p "+d.serverUserHome+"/.docker/buildx")
	d.dockerConfigDir = d.findDockerConfig()

	// Build secrets can have a variable such as HOME or DOCKER_CONFIG. The Docker CLI must keep its plugins. Without
	// build secrets, Docker Compose takes the DOCKER_CONFIG of the user from the env file.
	secrets := d.secretFlags()
	flags := ""
	hasSecrets := !php.Blank(secrets)
	if hasSecrets {
		flags = secrets + " -e DOCKER_CONFIG=" + helperDockerConfig
	}
	buildx := "-v " + d.serverUserHome + "/.docker/buildx:/root/.docker/buildx"
	if config.Get().Local() && (d.server.IP == "host.docker.internal" || d.server.ID == 0) {
		buildx = "-v coolify-buildx:/root/.docker/buildx"
	}
	authorities := d.authoritiesMount()
	run := "docker run -d "
	if !d.useBuildServer {
		run += "--network " + remote.Quote(d.destination.Text("network")) + " "
	}
	run += "--name " + d.uuid + " " + flags + " --rm "
	if d.dockerConfigDir != "" {
		run += "-v " + d.dockerConfigDir + ":/root/.docker/config.json:ro "
	} else if d.useBuildServer {
		throw(failure("Docker config file (~/.docker/config.json) of the SSH user (%s) not found on the build server (%s). Log in to your registry under Server \u2192 Docker Registries on the build server.", d.server.User, d.server.Name))
	}
	run += buildx + authorities + " -v /var/run/docker.sock:/var/run/docker.sock "
	if !d.useBuildServer {
		if d.pullRequest == 0 {
			run += seccompMounts(d.application.Text("custom_docker_run_options"))
		}
		run += " "
	}
	run += image
	if first {
		d.line("%s", "Preparing container with helper image: "+image)
	} else {
		d.line("Preparing container with helper image with updated envs.")
	}

	// "docker stop" returns before the name is free, so "docker run" could fail.
	d.removeContainer(d.uuid)
	commands := []command{{text: run, hidden: true, skipLog: hasSecrets}}
	if authorities != "" {
		commands = append(commands, command{text: d.inHelper("cat " + hostAuthorities + " >> " + helperAuthorities), hidden: true})
	}
	provider, err := gitclone.ProviderHostKeys(d.ctx, d.env.Cache)
	d.check(err)
	place, err := d.gitCredentials().Locate(d.ctx, d.application)
	d.check(err)
	commands = append(commands,
		command{text: d.inHelper("mkdir -p " + d.basedir)},
		command{text: d.inHelper(gitclone.SetupHelper(d.uuid, place.SSHHost(), provider, d.savedKnownHosts())), hidden: true})
	d.run(commands...)
	// A new helper with the commit of the branch must not run the pre-deployment command again.
	if first {
		d.preDeploymentCommand()
	}
}
