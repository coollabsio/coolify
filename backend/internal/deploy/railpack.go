package deploy

import (
	"slices"
	"strings"

	"app/internal/compose/php"
	settings "app/internal/config"
	"app/internal/dockerconf"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/internal/projectconfig"
	"app/internal/remote"
	"app/models"
)

const (
	railpackConfig = ".coolify/railpack.generated.json"
	railpackPlan   = "/artifacts/railpack-plan.json"
	// The helper image sets RAILPACK_VERSION, so the frontend matches the Railpack CLI. Older helper images need the
	// fallback to the version of the CLI.
	railpackFrontend = `ghcr.io/railwayapp/railpack-frontend:v${RAILPACK_VERSION:-$(railpack --version | cut -d " " -f 3)}`
)

// buildRailpackImage is build_railpack_image().
func (d *deployment) buildRailpackImage() {
	if !d.buildx {
		throw(failure("Railpack deployments require the Docker buildx CLI plugin on the build server. Install or enable docker buildx and retry the deployment."))
	}
	d.run(command{text: d.inHelper("DOCKER_CONFIG=/root/.docker docker buildx version >/dev/null 2>&1 && echo available || echo not-available"), hidden: true, save: "railpack_helper_buildx_available"})
	if d.savedText("railpack_helper_buildx_available") != "available" {
		throw(failure("Railpack deployments require the Docker buildx CLI plugin inside the Coolify helper container. The helper could not find buildx at /root/.docker/cli-plugins/docker-buildx. Pull the latest helper image and retry the deployment."))
	}
	variables := d.railpackVariables()
	config := d.writeRailpackConfig()

	d.line("Generating Railpack build plan.")
	d.run(
		command{text: d.inHelper(d.railpackPrepareCommand(variables, config)), hidden: true, skipLog: true},
		command{text: d.inHelper("cat " + railpackPlan), hidden: true, save: "railpack_plan"},
	)
	if plan, printed := d.saved["railpack_plan"]; printed {
		if settings.Get().Local() {
			d.hiddenLine("Final Railpack plan: " + plan)
		} else if parsed, _ := decodeDocument(plan); php.IsArray(parsed) {
			// The names of the variables stay out of the log.
			parsed.(*php.Array).Delete("secrets")
			d.hiddenLine("Final Railpack plan: " + prettyJSON(parsed))
		}
	}

	d.line("Building docker image with Railpack.")
	d.line("To check the current progress, click on Show Debug Logs.")
	static, image := d.setting.IsStatic, d.productionImageName
	if static {
		image = d.buildImageName
		if php.Truthy(d.application.Text("static_image")) {
			d.pullLatestImage(d.staticImage())
		}
	}
	d.run(d.buildScript(d.railpackBuildScript(image, variables))...)
	if static {
		d.buildRailpackStaticImage()
	}
}

// railpackVariables is railpack_build_variables(): all variables that must reach the build. Railpack makes each --env of
// `railpack prepare` a build secret of its plan, which is the only way to give a variable to the build commands.
func (d *deployment) railpackVariables() *php.Array {
	records := d.variablesOfBuild(func(v *models.EnvironmentVariable) bool {
		return v.IsBuildtime && !controls(v, "NIXPACKS") && !controls(v, "RAILPACK")
	})
	records = d.withoutLegacyKeys(append(records, d.variablesOfBuild(func(v *models.EnvironmentVariable) bool { return controls(v, "RAILPACK") })...))
	variables := php.NewArray()
	for _, variable := range d.resolveForBuild(records) {
		if d.usesRemoteSecret(variable.record) {
			variable.value = d.resolveVariable(variable.record)
		}
		if variable.value != "" {
			variables.Set(variable.key, variable.value)
		}
	}
	variables = d.withoutDottedVariables(variables, "Railpack")
	if install := d.application.Text("install_command"); php.Truthy(install) {
		variables.Set("RAILPACK_INSTALL_CMD", install)
	}
	variables.Set("RAILPACK_DEPLOY_APT_PACKAGES", railpackPackages(php.String(variables.Get("RAILPACK_DEPLOY_APT_PACKAGES"))))
	coolify := d.coolifyVariablesFor(true)
	for _, key := range coolify.Keys() {
		if value := coolify.Get(key); value != nil && value != "" {
			variables.Set(key, value)
		}
	}
	return variables
}

// railpackPackages is merge_railpack_deploy_apt_packages(). Without the "..." entry, the list replaces the packages that
// Railpack adds, for example libatomic1, which Node.js 25 and later needs at runtime.
func railpackPackages(text string) string {
	packages := slices.DeleteFunc(strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\n\v\f\r", r) }), func(name string) bool { return name == "0" })
	if !slices.Contains(packages, "...") {
		packages = slices.Insert(packages, 0, "...")
	}
	for _, tool := range []string{"curl", "wget"} {
		if !slices.Contains(packages, tool) {
			packages = append(packages, tool)
		}
	}
	return strings.Join(packages, " ")
}

// writeRailpackConfig is generate_railpack_config_file(). It returns the path in the repository, "" without a file.
func (d *deployment) writeRailpackConfig() string {
	file := d.workdir + "/railpack.json"
	// A symbolic link must not make Coolify copy a file from outside of the repository into the build context.
	d.run(command{text: d.inHelper("if [ ! -f " + file + " ]; then echo missing; else case \"$(realpath " + file + ")\" in \"$(realpath " + d.basedir + ")\"/*) echo exists ;; *) echo outside ;; esac; fi"), hidden: true, save: "railpack_config_exists"})
	switch d.savedText("railpack_config_exists") {
	case "outside":
		throw(failure("The repository railpack.json is a symbolic link to a file outside of the repository. Commit the file itself instead of a link to it."))
	case "exists":
	default:
		return ""
	}
	d.run(command{text: d.inHelper("cat " + file), hidden: true, save: "railpack_repository_config"})
	config := railpackRepositoryConfig(d.saved["railpack_repository_config"])
	if config.Len() == 0 {
		return ""
	}

	directory, target := d.workdir+"/.coolify", d.workdir+"/"+railpackConfig
	// The repository can have symbolic links at these names. Without the removal, Coolify would write to their targets.
	d.run(
		command{text: d.inHelper("if [ -L " + directory + " ]; then rm -f " + directory + "; fi; mkdir -p " + directory), hidden: true},
		command{text: d.inHelper("rm -f " + target + " && echo '" + phpvalue.Base64(railpackConfigFile(config)) + "' | base64 -d | tee " + target + " > /dev/null"), hidden: true},
	)
	if settings.Get().Local() {
		d.hiddenLine("Generated Railpack config: " + prettyJSON(config))
	}
	return railpackConfig
}

// railpackRepositoryConfig reads railpack.json and adds what Coolify needs. Railpack uses deploy.aptPackages of the file
// instead of RAILPACK_DEPLOY_APT_PACKAGES, so the tools of the healthcheck must also go into that list.
func railpackRepositoryConfig(text string) *php.Array {
	const source = "Invalid repository railpack.json: "
	decoded, err := decodeDocument(text)
	if err != nil {
		cause := &exception{message: projectconfig.JSONError(text, err)}
		cause.code = map[string]int{"Maximum stack depth exceeded": 1, "Control character error, possibly incorrectly encoded": 3, "Syntax error": 4,
			"Malformed UTF-8 characters, possibly incorrectly encoded": 5, "Single unpaired high surrogate in Unicode escape": 10}[cause.message]
		thrown := failure("%s", source+cause.message)
		thrown.code, thrown.previous = cause.code, cause
		throw(thrown)
	}
	config, _ := decoded.(*php.Array)
	if config == nil {
		throw(failure("%s", source+"expected a JSON object."))
	}
	if config.Len() == 0 {
		return config
	}
	if deploy := config.Array("deploy"); deploy != nil {
		if packages := deploy.Array("aptPackages"); packages != nil && packages.IsList() {
			withCheckTools(packages)
		}
	}
	if !config.Has("$schema") {
		config.Set("$schema", "https://schema.railpack.com")
	}
	return config
}

// railpackConfigFile is json_encode() with JSON_PRETTY_PRINT and JSON_UNESCAPED_SLASHES.
func railpackConfigFile(config *php.Array) string {
	return strings.ReplaceAll(prettyJSON(config), `\/`, "/")
}

func (d *deployment) railpackPrepareCommand(variables *php.Array, config string) string {
	text := "railpack prepare"
	if build := d.application.Text("build_command"); php.Truthy(build) {
		text += " --build-cmd " + remote.Quote(build)
	}
	if start := d.application.Text("start_command"); php.Truthy(start) {
		text += " --start-cmd " + remote.Quote(start)
	}
	for _, key := range variables.Keys() {
		text += " --env " + remote.Quote(php.String(key)+"="+php.String(variables.Get(key)))
	}
	if config != "" {
		text += " --config-file " + remote.Quote(config)
	}
	return text + " --plan-out " + railpackPlan + " " + d.workdir
}

// railpackBuildScript is railpack_build_command().
func (d *deployment) railpackBuildScript(image string, variables *php.Array) string {
	const environment = "the Railpack environment"
	variables = d.withoutDockerClientVariables(variables)
	cache := "--build-arg cache-key='" + d.application.UUID() + "'"
	if d.forceRebuild {
		cache = "--no-cache"
	}
	if variables.Len() > 0 {
		cache += " --build-arg secrets-hash=" + d.secretsHash(variables)
	}
	// The other variables come from the sourced build-time file, which fills in references such as $COOLIFY_URL. That file
	// has no buildpack variables.
	prefix, secrets := "", ""
	for _, key := range variables.StringKeys() {
		if envvars.IsBuildpackControl(key) {
			prefix += " " + remote.Quote(d.validBuildtimeKey(key, environment)+"="+php.String(variables.Get(key)))
		}
	}
	if prefix != "" {
		prefix = "env" + prefix + " "
	}
	for _, key := range variables.StringKeys() {
		key = d.validBuildtimeKey(key, environment)
		secrets += " --secret " + remote.Quote("id="+key+",env="+key)
	}
	build := prefix + "DOCKER_CONFIG=/root/.docker docker buildx build --builder coolify-railpack " + d.addHosts + d.customBuildArguments() +
		" --network host --build-arg BUILDKIT_SYNTAX=\"" + railpackFrontend + "\" " + cache + secrets +
		" -f " + railpackPlan + " --progress plain --load -t " + image + " " + d.workdir
	return "DOCKER_CONFIG=/root/.docker docker buildx create --name coolify-railpack --driver docker-container 2>/dev/null || true\n" +
		dockerconf.RailpackLocked(dockerconf.RailpackBootstrap+"; ("+d.withBuildtimeEnvironment(build)+")")
}
