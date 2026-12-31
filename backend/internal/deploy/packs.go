package deploy

import (
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/dockerconf"
	"app/internal/phpvalue"
	"app/internal/remote"
)

var credentials = regexp.MustCompile(`(?i)^(https?://)[^/@\s]*@`)

// withoutCredentials is gitUrlWithoutCredentials().
func withoutCredentials(url string) string { return credentials.ReplaceAllString(url, "$1") }

func (d *deployment) startLine() {
	d.line("%s", "Starting deployment of "+withoutCredentials(d.customRepository)+":"+d.application.Text("git_branch")+" to "+d.server.Name+".")
}

func (d *deployment) toBuildServer() {
	if d.useBuildServer {
		d.server = d.buildServer
	}
}

func (d *deployment) deploySimpleDockerfile() {
	d.toBuildServer()
	d.line("%s", "Starting deployment of "+d.application.Text("name")+" to "+d.server.Name+".")
	d.prepareBuilder(true)
	d.cmd(d.inHelper("echo '" + phpvalue.Base64(d.application.Text("dockerfile")) + "' | base64 -d | tee " + d.workdir + d.dockerfileLocation + " > /dev/null"))
	d.generateImageNames()
	d.generateComposeFile()
	if d.pullImageForAdditionalServer() {
		d.saveRuntimeEnvironment()
		d.rollingUpdate()
		return
	}
	// The image has no commit tag, so only a restart reuses it. A deployment builds the Dockerfile again.
	if d.isRestart && !d.forceRebuild {
		d.findImage()
		if d.reuseImage() {
			return
		}
	}
	d.validateEnvironmentVariableKeys(true)
	// The build reads this file. The runtime file replaces it after the build.
	d.saveBuildtimeEnvironment(nil)
	d.generateBuildEnvironment()
	d.addBuildVariablesToDockerfile()
	d.buildImage()
	d.rememberDockerfileBaseImage()
	d.release()
}

// release is the end of every build: the runtime variables, the registry and the new container.
func (d *deployment) release() {
	d.saveRuntimeEnvironment()
	d.pushToRegistry()
	d.rollingUpdate()
}

// pullImageForAdditionalServer pulls the image that the main server built and pushed before it queued this deployment.
func (d *deployment) pullImageForAdditionalServer() bool {
	if !d.isAdditionalServer || d.registryImage() == "" {
		return false
	}
	image := remote.Quote(d.productionImageName)
	d.line("%s", "Pulling image ("+d.productionImageName+") that the main server pushed. Build step skipped.")
	d.run(
		command{text: dockerconf.DockerConfigPrefix(d.server.Server) + "docker pull " + image, hidden: true},
		command{text: "docker images -q " + image + " 2>/dev/null", hidden: true, save: "local_image_found"},
	)
	if d.saved["local_image_found"] == "" {
		message := "Image (" + d.productionImageName + ") not found in the registry; the main server must push it first."
		if !d.server.canBuild() {
			message += " The server (" + d.server.Name + ") is set to deployments only and cannot build it."
		}
		throw(failure("%s", message))
	}
	return true
}

func (d *deployment) deployDockerImage() {
	d.dockerImage, d.dockerImageTag = d.registryImage(), d.resolveImageTag()
	name := d.dockerImage + ":" + d.dockerImageTag
	if digest, isHash := strings.CutPrefix(d.dockerImageTag, "sha256-"); isHash {
		name = d.dockerImage + "@sha256:" + digest
	}
	d.line("%s", "Starting deployment of "+name+" to "+d.server.Name+".")
	d.generateImageNames()
	d.prepareBuilder(true)
	d.generateComposeFile()
	d.saveRuntimeEnvironment()
	d.rollingUpdate()
}

// resolveImageTag is resolveDockerImageTag().
func (d *deployment) resolveImageTag() string {
	switch {
	case d.pullRequest != 0 && d.previewImageTag != "":
		return d.previewImageTag
	case (d.rollback || d.isRestart) && d.commit != "" && d.commit != "HEAD":
		// A restart reuses the tag of the running deployment, so it keeps a rollback.
		return d.commit
	case d.application.Text("docker_registry_image_tag") != "":
		return d.application.Text("docker_registry_image_tag")
	}
	return "latest"
}

func (d *deployment) deployDockerfile() {
	d.startLine()
	d.toBuildServer()
	if location := d.application.Text("dockerfile_location"); php.Truthy(location) {
		d.dockerfileLocation = validatePath(location, "dockerfile_location")
	}
	d.prepareBuilder(true)
	d.checkGit()
	d.generateImageNames()
	d.cloneRepository()
	if d.imageReused() {
		return
	}
	d.validateEnvironmentVariableKeys(true)
	d.cleanupGit()
	d.generateComposeFile()
	d.saveBuildtimeEnvironment(nil)
	d.generateBuildEnvironment()
	d.addBuildVariablesToDockerfile()
	d.buildImage()
	d.rememberDockerfileBaseImage()
	d.release()
}

// imageReused looks for the image of the commit, unless a rebuild is forced.
func (d *deployment) imageReused() bool {
	if d.forceRebuild {
		return false
	}
	d.findImage()
	return d.reuseImage()
}

// prepareSource is the start of the build packs that clone the repository only for a build.
func (d *deployment) prepareSource() (reused bool) {
	d.toBuildServer()
	d.startLine()
	d.prepareBuilder(true)
	d.checkGit()
	d.generateImageNames()
	if d.imageReused() {
		return true
	}
	d.validateEnvironmentVariableKeys(true)
	d.cloneRepository()
	d.cleanupGit()
	return false
}

func (d *deployment) deployNixpacks() {
	if d.prepareSource() {
		return
	}
	d.generateNixpacksConfiguration()
	d.generateComposeFile()
	d.saveBuildtimeEnvironment(nil)
	d.generateBuildEnvironment()
	d.buildImage()
	d.release()
}

func (d *deployment) deployRailpack() {
	if d.prepareSource() {
		return
	}
	d.generateComposeFile()
	d.saveBuildtimeEnvironment(nil)
	d.generateBuildEnvironment()
	d.buildRailpackImage()
	d.release()
}

func (d *deployment) deployStatic() {
	if d.prepareSource() {
		return
	}
	d.generateComposeFile()
	d.saveBuildtimeEnvironment(nil)
	d.buildStaticImage()
	d.release()
}

func (d *deployment) deployPullRequest() {
	switch d.buildPack {
	case "dockerimage":
		d.deployDockerImage()
		return
	case "dockercompose":
		d.deployCompose()
		return
	}
	d.toBuildServer()
	d.markNewVersionHealthy(true)
	d.generateImageNames()
	d.line("%s", "Starting pull request (#"+php.String(int(d.pullRequest))+") deployment of "+d.customRepository+":"+d.application.Text("git_branch")+".")
	d.prepareBuilder(true)
	d.checkGit()
	d.cloneRepository()
	d.cleanupGit()
	if d.buildPack == "dockerfile" {
		d.ensureForkDockerfileInRepository()
	}
	d.validateEnvironmentVariableKeys(true)
	if d.buildPack == "nixpacks" {
		d.generateNixpacksConfiguration()
	}
	d.generateComposeFile()
	d.saveBuildtimeEnvironment(nil)
	d.generateBuildEnvironment()
	if d.buildPack == "dockerfile" {
		d.addBuildVariablesToDockerfile()
	}
	switch d.buildPack {
	case "railpack":
		d.buildRailpackImage()
	case "static":
		d.buildStaticImage()
	default:
		d.buildImage()
	}
	d.rememberDockerfileBaseImage()
	d.release()
}

func (d *deployment) justRestart() {
	d.line("%s", "Restarting "+d.customRepository+":"+d.application.Text("git_branch")+" on "+d.server.Name+".")
	// The helper of a restart runs on the deployment server. reuseImage() can start a full build, which needs the build
	// server again.
	useBuildServer := d.useBuildServer
	d.useBuildServer = false
	d.prepareBuilder(true)
	d.checkGit()
	d.generateImageNames()
	d.findImage()
	d.useBuildServer = useBuildServer
	d.reuseImage()
	d.transition("finished")
	d.linkReusedScans()
}

// reuseImage is should_skip_build(): it starts the image that findImage() found when nothing of the build changed. A
// restart that must build runs a whole deployment here.
func (d *deployment) reuseImage() bool {
	start := func() bool {
		d.skipBuild = true
		d.generateComposeFile()
		d.release()
		return true
	}
	if d.saved["local_image_found"] != "" {
		if d.isAdditionalServer {
			d.line("%s", "Image found ("+d.productionImageName+") with the same Git Commit SHA. Build step skipped.")
			return start()
		}
		// Secrets of a secret manager can change without a change in Coolify, so they always build.
		if d.hasRemoteBuildSecrets() {
			d.line("Remote build-time secrets are configured. Running the build to check for updated values.")
		} else {
			var change application.Change
			var outdated string
			d.tx(func(u *apiwrite.Unit) (err error) {
				change, err = application.PendingChange(u, d.application)
				if err == nil && !change.RequiresBuild() {
					outdated, err = application.OutdatedImageReason(u, d.application, d.commit, d.mainServer.ID)
				}
				return err
			})
			switch {
			case outdated != "":
				d.line("%s. Rebuilding image.", strings.ToUpper(outdated[:1])+outdated[1:])
			case !change.RequiresBuild():
				same := " with the same Git Commit SHA"
				if php.Truthy(d.application.Text("dockerfile")) {
					same = ""
				}
				d.line("%s", "No build configuration changed & image found ("+d.productionImageName+")"+same+". Build step skipped.")
				return start()
			case change.Unknown():
				d.line("The last deployment stored no configuration snapshot. Rebuilding image.")
			default:
				d.line("Build configuration changed. Rebuilding image.")
			}
		}
	} else {
		if d.isAdditionalServer && d.buildPack != "dockercompose" {
			message := "Image (" + d.productionImageName + ") not found in the registry; the main server must push it first."
			if d.server.canBuild() {
				message += " Additional servers do not build, so they run the same image as the main server."
			} else {
				message += " The server (" + d.server.Name + ") is set to deployments only and cannot build it."
			}
			throw(failure("%s", message))
		}
		d.line("%s", "Image not found ("+d.productionImageName+"). Building new image.")
	}
	if d.disableCache {
		d.forceRebuild = true
	}
	if d.restartOnly {
		d.restartOnly = false
		if !d.useBuildServer {
			// The restart skipped the selection of a build server.
			d.selectBuildServer()
			if d.useBuildServer {
				d.detectBuildKit()
			}
		}
		d.decide()
	}
	return false
}

// findImage is check_image_locally_or_remotely().
func (d *deployment) findImage() {
	// The main server can build the same commit again with the same tag, so an additional server always pulls.
	if d.pullImageForAdditionalServer() {
		return
	}
	look := command{text: "docker images -q " + d.productionImageName + " 2>/dev/null", hidden: true, save: "local_image_found"}
	d.run(look)
	if d.saved["local_image_found"] == "" && php.Truthy(d.registryImage()) {
		d.line("%s", "Image ("+d.productionImageName+") not found on the server. Pulling it from the Docker registry.")
		d.run(command{text: dockerconf.DockerConfigPrefix(d.server.Server) + "docker pull " + remote.Quote(d.productionImageName) + " 2>/dev/null", ignoreErrors: true, hidden: true})
		d.run(look)
	}
}
