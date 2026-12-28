package deploy

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/internal/remote"
)

const nixpacksPlanPath = "/artifacts/thegameplan.json"

// imageBuild is one docker build command.
type imageBuild struct {
	image    string // The tag that the build gets.
	file     string // The path of the Dockerfile.
	flags    string // Between "docker build " and the --add-host flags.
	nixpacks bool
	inline   bool // The Dockerfile is a setting of the application.
}

// buildImage is build_image().
func (d *deployment) buildImage() {
	if !d.dockerSecrets {
		// The build arguments can have the variables of Coolify already.
		coolify := d.coolifyVariablesFor(true)
		for _, name := range coolify.StringKeys() {
			argument := "--build-arg " + remote.Quote(d.validBuildtimeKey(name, "the Coolify build environment"))
			if d.buildArgs == nil {
				d.buildArgs = php.NewArray()
			}
			if !slices.Contains(d.buildArgs.Values(), any(argument)) {
				d.buildArgs.Append(argument)
			}
		}
	}
	args := joined(d.buildArgs)

	d.line("----------------------------------------")
	if d.disableCache {
		d.line("Docker build cache is disabled. It will not be used during the build process.")
	}
	if d.buildPack == "static" {
		d.line("Static deployment. Copying static assets to the image.")
	} else {
		d.line("Building docker image started.")
		d.line("To check the current progress, click on Show Debug Logs.")
	}

	static := d.setting.IsStatic
	if static && php.Truthy(d.application.Text("static_image")) {
		d.pullLatestImage(d.staticImage())
		d.line("Continuing with the building process.")
	}
	build := d.mainBuild()
	if build.nixpacks {
		d.prepareNixpacksBuild(build)
	}
	if d.dockerSecrets {
		d.modifyDockerfileForSecrets(build.file, "")
	}
	d.run(d.buildScript(d.dockerBuild(build, args))...)
	if build.nixpacks {
		d.run(command{text: d.inHelper("rm " + nixpacksPlanPath), hidden: true})
	}
	if static {
		d.run(d.staticFilesBuild(args)...)
	}
	d.line("Building docker image completed.")
}

// mainBuild is the build of the source. A static site copies its files into the production image later.
func (d *deployment) mainBuild() imageBuild {
	static := d.setting.IsStatic
	b := imageBuild{image: d.productionImageName, file: d.workdir + d.dockerfileLocation, flags: d.buildTarget + " "}
	if static {
		b.image = d.buildImageName
	}
	switch {
	case !static && php.Truthy(d.application.Text("dockerfile")):
		b.flags, b.inline = "--pull "+b.flags, true
	case d.buildPack == "nixpacks":
		b.flags, b.file, b.nixpacks = "", d.workdir+"/.nixpacks/Dockerfile", true
	}
	return b
}

// prepareNixpacksBuild lets Nixpacks write its Dockerfile.
func (d *deployment) prepareNixpacksBuild(b imageBuild) {
	d.nixpacksPlan = phpvalue.Base64(d.nixpacksPlan)
	d.run(command{text: d.inHelper("echo '" + d.nixpacksPlan + "' | base64 -d | tee " + nixpacksPlanPath + " > /dev/null"), hidden: true, skipLog: true})
	cache := " --cache-key '" + d.application.UUID() + "'"
	if d.forceRebuild {
		cache = " --no-cache"
	}
	d.run(
		command{text: d.inHelper("nixpacks build -c " + nixpacksPlanPath + cache + " --no-error-without-start -n " + b.image + " " + d.workdir + " -o " + d.workdir), hidden: true},
		command{text: d.inHelper("cat " + b.file), hidden: true},
	)
}

// dockerBuild is the command of a build.
func (d *deployment) dockerBuild(b imageBuild, args string) string {
	text := "docker build "
	if d.forceRebuild {
		text += "--no-cache "
	}
	text += b.flags + d.addHosts + d.customBuildArguments() + " --network host -f " + b.file
	if d.dockerSecrets || d.buildkit {
		text = "DOCKER_BUILDKIT=1 " + text
	}
	switch {
	case d.dockerSecrets:
		if php.Truthy(d.buildSecrets) {
			text += " " + d.buildSecrets
		}
		text += " --progress plain -t " + b.image + " " + d.workdir
		if b.inline {
			return text // PHP starts this build without the build-time variables.
		}
	case d.buildkit:
		text += " --progress plain -t " + b.image + " " + args + " " + d.workdir
	case b.nixpacks:
		text += " -t " + b.image + " " + args + " " + d.workdir
	default:
		text += " " + args + " -t " + b.image + " " + d.workdir
	}
	return d.withBuildtimeEnvironment(text)
}

// buildScript has the commands that write, show and run a build script.
func (d *deployment) buildScript(script string) []command {
	return []command{
		{text: d.inHelper("echo '" + phpvalue.Base64(script) + "' | base64 -d | tee " + buildScriptPath + " > /dev/null"), hidden: true},
		{text: d.inHelper("cat " + buildScriptPath), hidden: true},
		{text: d.inHelper("bash " + buildScriptPath), hidden: true},
	}
}

// withBuildtimeEnvironment is wrap_build_command_with_env_export(): the shell fills in variables such as
// APP_URL=$COOLIFY_URL.
func (d *deployment) withBuildtimeEnvironment(build string) string {
	// A build-time DOCKER_CONFIG must not move the Docker CLI away from its plugins (buildx, compose).
	build = "export DOCKER_CONFIG=" + helperDockerConfig + " && " + build
	if !d.useBuildtimeLauncher {
		return "cd " + d.workdir + " && set -a && source " + buildTimeEnvPath + " && set +a && " + build
	}
	return "cd " + d.workdir + " && bash " + buildTimeEnvLauncher + " /bin/bash -c " + remote.Quote(build)
}

var buildOptionPlaceholder = regexp.MustCompile(`\{\{([^}]*)\}\}`)

// customBuildArguments is customDockerBuildArguments(): the arguments have a leading space.
func (d *deployment) customBuildArguments() string {
	options, err := apiwrite.DockerBuildOptions(d.application.Text("custom_docker_build_options"))
	if err != nil {
		throw(failure("%s", "Custom Docker build options: "+err.Error()))
	}
	branch := d.application.Text("git_branch")
	if d.pullRequest != 0 {
		branch = "pull/" + php.String(int(d.pullRequest)) + "/head"
	}
	values := map[string]string{"{{COOLIFY_BRANCH}}": branch, "{{COOLIFY_RESOURCE_UUID}}": d.application.UUID(), "{{SOURCE_COMMIT}}": d.commit}
	var out strings.Builder
	for _, option := range options {
		out.WriteString(" " + remote.Quote(buildOptionPlaceholder.ReplaceAllStringFunc(option, func(match string) string {
			if value, known := values[match]; known {
				return value
			}
			return match
		})))
	}
	return out.String()
}

// joined is $list->implode(' ').
func joined(list *php.Array) string {
	texts := make([]string, 0, list.Len())
	for _, value := range list.Values() {
		texts = append(texts, php.String(value))
	}
	return strings.Join(texts, " ")
}
