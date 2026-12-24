package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/dockerconf"
	"app/internal/remote"
)

const buildFingerprintLabel = "coolify.build-fingerprint"

// buildFingerprint is docker_compose_build_fingerprint().
func (d *deployment) buildFingerprint(environment *php.Array) string {
	var settings *php.Array
	d.tx(func(u *apiwrite.Unit) (err error) {
		settings, err = application.BuildItems(u, d.application)
		return err
	})
	sum := sha256.Sum256([]byte(php.EncodeJSON(php.List(settings, php.List(environment.Values()...), d.coolifyVariables))))
	return hex.EncodeToString(sum[:])
}

// addBuildFingerprint is add_build_fingerprint_to_compose().
func addBuildFingerprint(file *php.Array, fingerprint string) {
	services := composeServices(file)
	for _, name := range services.Keys() {
		if services.Array(name).Get("build") == nil {
			continue
		}
		service, build := buildSection(services.Array(name))
		labels := listOrMap(build.Get("labels"))
		if labels.IsList() {
			labels.Append(buildFingerprintLabel + "=" + fingerprint)
		} else {
			labels.Set(buildFingerprintLabel, fingerprint)
		}
		build.Set("labels", labels)
		services.Set(name, service)
	}
}

// canReuseComposeImages is can_reuse_docker_compose_images(). Only an image with the commit in its tag counts, because
// an image name of the Compose file can be an older build.
func (d *deployment) canReuseComposeImages(file *php.Array) bool {
	if d.forceRebuild || d.useBuildServer || d.pullRequest != 0 || file == nil || php.Truthy(d.composeBuildCommand) ||
		php.Blank(d.composeBuildFingerprint) || php.Blank(d.commit) || d.commit == "HEAD" {
		return false
	}
	var images []string
	services := composeServices(file)
	for _, name := range services.StringKeys() {
		service := services.Array(name)
		if service.Get("build") == nil {
			continue
		}
		image := d.application.UUID() + "_" + name + ":" + d.commit
		if service.Get("image") != any(image) {
			return false
		}
		images = append(images, image)
	}
	if len(images) == 0 {
		return false
	}
	const key = "compose_image_fingerprints"
	d.run(command{text: "docker image inspect --format " + remote.Quote(`{{ index .Config.Labels "`+buildFingerprintLabel+`" }}`) + " " + quotedWords(images) + " 2>/dev/null",
		hidden: true, ignoreErrors: true, save: key})
	found := strings.Split(d.savedText(key), "\n")
	if len(found) != len(images) || slices.ContainsFunc(found, func(line string) bool { return trim(line) != d.composeBuildFingerprint }) {
		return false
	}
	d.line("Images found with the same Git Commit SHA and build inputs. Build step skipped.")
	return true
}

// buildComposeImages is build_docker_compose_images(). file is nil for a raw Compose file.
func (d *deployment) buildComposeImages(file, environment *php.Array) {
	d.ensureBuildContextsInRepository(file)
	d.modifyComposeDockerfiles(file)
	d.line("Pulling & building required images.")
	if environment == nil {
		environment = d.buildtimeVariables()
	}
	variables := php.List(environment.Values()...)
	for _, line := range d.composeBuildInterpolation(file, environment) {
		variables.Append(line)
	}
	d.saveBuildtimeEnvironment(variables)

	args := ""
	if !yes(d.setting, "use_build_secrets") && d.buildArgs != nil && d.buildArgs.Len() > 0 {
		args = joined(d.buildArgs)
	}
	prefix := ""
	if d.buildkit {
		prefix = "DOCKER_BUILDKIT=1 "
	}
	if php.Truthy(d.composeBuildCommand) {
		d.runComposeBuildCommand(prefix, args)
		return
	}
	build := prefix + d.composeCommand(buildTimeEnvPath, true, d.workdir) + " build --pull"
	if d.forceRebuild {
		build += " --no-cache"
	}
	if !yes(d.setting, "use_build_secrets") && d.buildArgs != nil && d.buildArgs.Len() > 0 {
		build += " " + args
		d.line("Adding build arguments to Docker Compose build command.")
	}
	// One call gives each build the secrets of all services, so scoped secrets need one call for each service.
	commands := []string{build}
	if file != nil && d.hasScopedBuildSecrets() {
		commands = nil
		services := composeServices(file)
		for _, name := range services.StringKeys() {
			if services.Array(name).Get("build") != nil {
				commands = append(commands, build+" "+remote.Quote(name))
			}
		}
		d.line("Building each Compose service separately, so that each build gets only its own build secrets.")
	}
	for _, command := range commands {
		d.run(composeCall(d.inHelper(command)))
	}
}

func composeCall(text string) command { return command{text: text, hidden: true} }

// composeCommand is the start of a docker compose command for the Compose file of this deployment.
func (d *deployment) composeCommand(envFile string, named bool, directory string) string {
	project := ""
	if named {
		project = " --project-name " + d.composeProjectName()
	}
	return d.coolifyVariables + " docker compose --env-file " + envFile + project + " --project-directory " + directory + " -f " + directory + d.composeLocation
}

var noCacheFlag = apiwrite.Regex(`/(?:^|\s)--no-cache(?:[\s=]|$)/`)

func (d *deployment) runComposeBuildCommand(prefix, args string) {
	if d.hasScopedBuildSecrets() {
		d.line("Warning: a custom build command builds all services in one call, so Docker Compose gives each build the build secrets of all services, also the ones limited to other containers.")
	}
	text := prefix + injectComposeFlags(d.composeBuildCommand, d.workdir+d.composeLocation, buildTimeEnvPath)
	if injected := injectBuildArgs(text, args); injected != text {
		text = injected
		d.line("Adding build arguments to custom Docker Compose build command.")
	}
	if d.forceRebuild && !noCacheFlag.Match(text) {
		text = injectBuildArgs(text, "--no-cache")
	}
	d.withShellSyntaxHint("build", d.composeBuildCommand, func() {
		d.run(composeCall(d.inHelper("cd " + d.basedir + " && " + text)))
	})
}

// withShellSyntaxHint explains a shell syntax error in a custom command. PHP does it only for a RuntimeException,
// which a failed command is not.
func (d *deployment) withShellSyntaxHint(kind, text string, step func()) {
	thrown := attempt(step)
	if thrown == nil {
		return
	}
	if thrown.class == "RuntimeException" && (strings.Contains(thrown.message, "matching `'") || strings.Contains(thrown.message, "unexpected EOF")) {
		throw(failure("Custom %s command failed due to shell syntax error. Please check your command for special characters (like unmatched quotes): %s", kind, text))
	}
	throw(thrown)
}

var (
	composeFileFlag = apiwrite.Regex(`/(?:^|\s)(?:-f(?:[=\s]|[.\/~]|$)|--file(?:=|\s))/`)
	envFileFlag     = apiwrite.Regex(`/(?:^|\s)--env-file(?:=|\s)/`)
	composeWords    = regexp.MustCompile(`docker[\s\v]+compose`)
	buildWords      = regexp.MustCompile(`( builder build| buildx build| build)(?:[\s\v]|$)`)
	groupReference  = regexp.MustCompile(`\\[\\$]|\\[0-9]{1,2}|\$[0-9]{1,2}|\$\{[0-9]{1,2}\}`)
)

// injectComposeFlags is injectDockerComposeFlags().
func injectComposeFlags(command, composeFile, envFile string) string {
	replacement := "docker compose"
	if !composeFileFlag.Match(command) {
		replacement += " -f " + composeFile
	}
	if !envFileFlag.Match(command) {
		replacement += " --env-file " + envFile
	}
	at := composeWords.FindStringIndex(command)
	if at == nil {
		return command
	}
	return command[:at[0]] + expandGroups(replacement, command[at[0]:at[1]]) + command[at[1]:]
}

// injectBuildArgs is injectDockerComposeBuildArgs().
func injectBuildArgs(command, args string) string {
	if !php.Truthy(trim(args)) {
		return command
	}
	at := buildWords.FindStringSubmatchIndex(command)
	if at == nil {
		return command
	}
	word := command[at[2]:at[3]]
	return command[:at[2]] + word + " " + expandGroups(args, word, word) + command[at[3]:]
}

// expandGroups is what preg_replace() does with $1, ${1} and \1 in a replacement. PHP also does it with these texts in
// a build argument.
func expandGroups(replacement string, groups ...string) string {
	return groupReference.ReplaceAllStringFunc(replacement, func(reference string) string {
		if reference == `\\` || reference == `\$` {
			return reference[1:]
		}
		if number := php.Int(strings.Trim(reference, `\${}`)); number < len(groups) {
			return groups[number]
		}
		return ""
	})
}

// ensurePreviewImagesHaveNoReservedLabels is ensurePreviewImagesHaveNoReservedLabels(). An image of a pull request can
// have labels that change the proxy or the resources of Coolify.
func (d *deployment) ensurePreviewImagesHaveNoReservedLabels() {
	if d.pullRequest == 0 || d.sameRepository() && !d.publicPreviews() || d.application.Text("build_pack") == "dockerimage" {
		return
	}
	images := []string{d.productionImageName}
	if d.application.Text("build_pack") == "dockercompose" {
		if images = d.builtComposeImages(); len(images) == 0 {
			return
		}
	}
	const key = "preview_image_labels"
	delete(d.saved, key)
	d.run(command{text: "docker image inspect --format " + remote.Quote("{{json .Config.Labels}}") + " " + quotedWords(images) + " 2>/dev/null", hidden: true, ignoreErrors: true, save: key})
	// Each image has one line: its labels as a JSON object, or null without labels.
	lines := strings.Split(php.StrTrim(d.saved[key]), "\n")
	readable := len(lines) == len(images)
	var reserved []string
	for _, line := range lines {
		if trim(line) == "null" {
			continue
		}
		labels, ok := php.DecodeJSON(line).(*php.Array)
		if !ok {
			readable = false
			continue
		}
		for _, name := range labels.StringKeys() {
			if reservedLabel(name) && name != "coolify.deploymentId" && name != buildFingerprintLabel && !slices.Contains(reserved, name) {
				reserved = append(reserved, name)
			}
		}
	}
	reserved = reserved[:min(5, len(reserved))]
	for i, name := range reserved {
		reserved[i] = limited(name, 100)
	}
	switch {
	case !readable:
		d.stopCompose("Coolify could not read the labels of the images that this preview starts ("+strings.Join(images, ", ")+"), so it cannot check them.", nil)
	case len(reserved) > 0:
		d.stopCompose("an image that this preview starts has labels that configure the proxy or Coolify ("+strings.Join(reserved, ", ")+"). A preview gets these labels only from Coolify. Remove them from the Dockerfile and the base image of the pull request.", nil)
	}
}

// reservedLabel is Application::isReservedContainerLabelKey().
func reservedLabel(key string) bool {
	key = strings.ToLower(php.StrTrim(key))
	return strings.HasPrefix(key, "traefik.") || strings.HasPrefix(key, "caddy") || strings.HasPrefix(key, "coolify.")
}

func (d *deployment) generatedServices() *php.Array {
	parsed, err := yaml.Parse(d.generatedCompose, yaml.DefaultMaxAliases)
	d.check(err)
	document, _ := parsed.(*php.Array)
	return composeServices(document)
}

// builtComposeImages are the images that this deployment builds from the repository. Docker Compose names the image of
// a service without one.
func (d *deployment) builtComposeImages() (images []string) {
	services := d.generatedServices()
	var built []string
	for _, name := range services.StringKeys() {
		service := services.Array(name)
		if service == nil || php.Blank(service.Get("build")) {
			continue
		}
		image := service.Get("image")
		if !php.Truthy(image) {
			image = d.composeProjectName() + "-" + name
		}
		built = append(built, php.String(image))
	}
	if len(built) == 0 {
		return nil
	}
	d.tx(func(u *apiwrite.Unit) (err error) {
		// An image keeps its text when Coolify cannot resolve its variables, so the label check fails for it.
		built, err = application.ResolveComposeImages(u, d.application, d.pullRequest != 0, built...)
		return err
	})
	for _, image := range built {
		if !slices.Contains(images, image) {
			images = append(images, image)
		}
	}
	return images
}

// pullComposeImages is pull_docker_compose_images(). It runs before the current deployment stops. An image of this
// build stays out, because a pull fails for it or replaces it with an older one.
func (d *deployment) pullComposeImages() {
	if php.Truthy(d.composeBuildCommand) && !d.useBuildServer {
		d.line("Skipping the image pull before stopping the current deployment, because the custom build command can build images outside of Docker Compose.")
		return
	}
	services := registryServices(d.generatedServices())
	if len(services) == 0 {
		return
	}
	d.line("Pulling image-based services before stopping the current deployment.")
	pull := " pull --ignore-buildable " + quotedWords(services)
	if d.useBuildServer {
		d.writeConfigurations(false)
		d.server = d.mainServer
		d.run(composeCall(dockerconf.DockerConfigPrefix(d.server.Server) + d.composeCommand(d.configurationDir+"/.env", true, d.configurationDir) + pull))
		return
	}
	d.run(composeCall(d.inHelper(d.withoutHelperSecrets(d.composeCommand(d.workdir+"/.env", true, d.workdir) + pull))))
}

// registryServices is registry_image_compose_services().
func registryServices(services *php.Array) (names []string) {
	var built []any
	for _, name := range services.Keys() {
		if service := services.Array(name); service != nil && !php.Blank(service.Get("build")) && php.Truthy(service.Get("image")) {
			built = append(built, service.Get("image"))
		}
	}
	for _, name := range services.Keys() {
		service := services.Array(name)
		if service == nil || php.Blank(service.Get("image")) || !php.Blank(service.Get("build")) || slices.Contains(built, service.Get("image")) {
			continue
		}
		names = append(names, php.String(name))
	}
	return names
}

const projectMounts = `{"name":{{json .Name}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"imageVolumes":{{json .Config.Volumes}},"mounts":{{json .Mounts}}}`

// removeContainersWithRemovedVolumes is remove_containers_with_removed_volumes(). Docker Compose would give a new
// container the volume that the user deleted in Coolify.
func (d *deployment) removeContainersWithRemovedVolumes() {
	const key = "compose_project_mounts"
	d.run(command{text: "docker ps -aq --filter " + remote.Quote("label=com.docker.compose.project="+d.application.UUID()) + " | xargs -r docker inspect --format " +
		remote.Quote(projectMounts) + " 2>/dev/null || true", hidden: true, ignoreErrors: true, save: key, replace: true})
	parsed, err := compose.ParseDocument(d.generatedCompose)
	d.checkCompose(err)
	document, _ := parsed.(*php.Array)
	var names []string
	d.tx(func(u *apiwrite.Unit) error {
		volumes, err := d.volumes(u)
		for _, volume := range volumes {
			names = append(names, volume.Text("name"))
		}
		return err
	})
	for _, removed := range compose.ContainersWithRemovedVolumes(d.saved[key], composeServices(document), d.application.UUID(), names) {
		d.line("%s", "Removing container "+removed.Container+", so that it does not keep the deleted volume "+removed.Volume+".")
		// Without --time, Docker waits for the stop_grace_period of the Compose file, as Compose does.
		d.run(command{text: "docker stop " + remote.Quote(removed.Container), hidden: true, ignoreErrors: true})
		d.removeContainer(removed.Container)
	}
}

func (d *deployment) volumes(u *apiwrite.Unit) ([]*apiwrite.Record, error) {
	return u.List("local_persistent_volume", "id", "resource_type=$1 AND resource_id=$2", d.application.Model.Class, d.application.ID())
}

// startComposeServices is start_docker_compose_services(). writeConfigurations writes the content files first, because
// Docker makes a directory for a missing bind source.
func (d *deployment) startComposeServices() {
	d.removeContainersWithRemovedVolumes()
	start := func(text string) command { return command{text: text, logType: remote.Stdout, commandHidden: true} }
	directory, raw := d.configurationDir, d.rawCompose()
	if !php.Truthy(d.composeStartCommand) {
		if !raw && !d.preserveRepository {
			directory = d.workdir
		}
		// writeConfigurations changes the location for a preview.
		text := d.composeCommand(directory+"/.env", true, directory) + " up -d"
		d.writeConfigurations(true)
		if raw {
			d.composeLocation = "/docker-compose.yaml"
			text = d.composeCommand(directory+"/.env", false, directory) + " up -d"
		}
		if !raw && !d.preserveRepository {
			text = d.inHelper(d.withoutHelperSecrets(text))
		}
		d.run(start(text))
		return
	}
	if raw {
		text := injectComposeFlags(d.composeStartCommand, directory+d.composeLocation, directory+"/.env")
		d.writeConfigurations(true)
		d.withShellSyntaxHint("start", d.composeStartCommand, func() {
			d.run(start(d.inHelper(d.withoutHelperSecrets("cd " + d.workdir + " && " + text))))
		})
		return
	}
	if !d.preserveRepository {
		directory = d.workdir
	}
	text := injectComposeFlags(d.composeStartCommand, directory+d.composeLocation, directory+"/.env")
	d.writeConfigurations(true)
	if !d.preserveRepository {
		d.run(start(d.inHelper(d.withoutHelperSecrets("cd " + d.basedir + " && " + text))))
		return
	}
	text = "cd " + directory + " && " + text
	if d.server.IsNonRoot() {
		// A non-root user cannot cd into the directory. The sudo parser runs one sh -c script as root.
		text = "sh -c " + remote.Quote(text)
	}
	d.run(start(text))
}
