package deploy

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/remote"
)

// buildState holds the fields that only this part of the job uses.
type buildState struct{}

var (
	registryName = apiwrite.PatternOf("DOCKER_IMAGE_NAME_PATTERN")
	registryTag  = apiwrite.PatternOf("DOCKER_IMAGE_TAG_PATTERN")
)

// pushToRegistry is push_to_docker_registry().
func (d *deployment) pushToRegistry() {
	image := d.registryImage()
	if !filled(image) || d.restartOnly || d.buildPack == "dockerimage" || d.isAdditionalServer {
		return
	}
	var outside bool
	d.tx(func(u *apiwrite.Unit) (err error) {
		outside, err = application.MemberCanReplaceImage(u, d.application, d.team)
		return err
	})
	if outside {
		throw(failure("%s", "A resource that a member with access to this application cannot change uses the Docker image "+image+". "+
			"Set a different Docker image name, or give the member access to that resource."))
	}
	built := remote.Quote(d.productionImageName)
	if e := attempt(func() {
		d.instant(d.server, "docker images --format '{{json .}}' "+d.productionImageName)
		d.line("----------------------------------------")
		d.line("%s", "Pushing image to docker registry ("+d.productionImageName+").")
		d.run(command{text: d.inHelper("docker push " + built), hidden: true})
		if tag := d.application.Text("docker_registry_image_tag"); !php.Blank(tag) && d.pullRequest == 0 {
			tagged := remote.Quote(image + ":" + tag)
			d.line("%s", "Tagging and pushing image with "+tag+" tag.")
			d.run(
				command{text: d.inHelper("docker tag " + built + " " + tagged), ignoreErrors: true, hidden: true},
				command{text: d.inHelper("docker push " + tagged), ignoreErrors: true, hidden: true},
			)
		}
	}); e != nil {
		d.line("Failed to push image to docker registry. Please check debug logs for more information.")
		thrown := failure("%s", e.class+": "+e.message)
		thrown.code, thrown.previous = e.code, e
		throw(thrown)
	}
}

// validateRegistryImageConfiguration is validateDockerRegistryImageConfiguration(). It runs in the constructor.
func (d *deployment) validateRegistryImageConfiguration() {
	if name := d.registryImage(); !php.Blank(name) && !registryName.Match(name) {
		throw(failure("Docker registry image name contains invalid characters."))
	}
	if tag := d.application.Text("docker_registry_image_tag"); !php.Blank(tag) && !registryTag.Match(tag) {
		throw(failure("Docker registry image tag contains invalid characters."))
	}
	if !php.Blank(d.previewImageTag) && !registryTag.Match(d.previewImageTag) {
		throw(failure("Docker registry preview image tag contains invalid characters."))
	}
}

// generateImageNames is generate_image_names().
func (d *deployment) generateImageNames() {
	repository := d.registryImage()
	if !php.Truthy(repository) {
		repository = d.application.UUID()
	}
	name := func(build, production string) {
		d.buildImageName, d.productionImageName = repository+":"+build, repository+":"+production
	}
	switch {
	case php.Truthy(d.application.Text("dockerfile")):
		name("build", "latest")
	case d.buildPack == "dockerimage":
		d.productionImageName = d.dockerImage + ":" + d.dockerImageTag
		if digest, isHash := strings.CutPrefix(d.dockerImageTag, "sha256-"); isHash {
			d.productionImageName = d.dockerImage + "@sha256:" + digest
		}
	case d.pullRequest != 0:
		name(d.previewTag("-build"), d.previewTag(""))
	default:
		runes := []rune(d.commit)
		d.dockerImageTag = string(runes[:min(len(runes), 128)])
		name(d.dockerImageTag+"-build", d.dockerImageTag)
	}
}

// previewTag is previewImageTag().
func (d *deployment) previewTag(suffix string) string {
	prefix := "pr-" + php.String(int(d.pullRequest)) + "-"
	commit := []byte(d.commit)
	if d.commit == "HEAD" || php.Blank(d.commit) {
		commit = []byte(d.uuid)
	}
	for i, c := range commit {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("_.-", c) >= 0) {
			commit[i] = '-'
		}
	}
	commit = commit[:min(len(commit), max(1, 128-len(prefix)-len(suffix)))]
	if len(commit) == 0 {
		commit = []byte("HEAD")
	}
	return prefix + string(commit) + suffix
}

// dockerClientVariable is is_reserved_docker_client_env_key().
func dockerClientVariable(key string) bool {
	return slices.Contains([]string{
		"BUILDKIT_HOST", "BUILDX_BUILDER", "BUILDX_CONFIG", "DOCKER_API_VERSION", "DOCKER_BUILDKIT", "DOCKER_CERT_PATH",
		"DOCKER_CLI_EXPERIMENTAL", "DOCKER_CONFIG", "DOCKER_CONTEXT", "DOCKER_HOST", "DOCKER_TLS", "DOCKER_TLS_VERIFY",
	}, php.Upper(key))
}

// withoutDockerClientVariables is without_reserved_docker_client_variables().
func (d *deployment) withoutDockerClientVariables(variables *php.Array) *php.Array {
	return variables.Filter(func(key, _ any) bool { return !dockerClientVariable(php.String(key)) })
}
