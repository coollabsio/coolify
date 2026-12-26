package createapplication

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
)

// named makes the names of CreateDockerfileApplication and CreateDockerImageApplication.
func named(prefix string) (first string, rename func(string) (string, error), err error) {
	id, err := apiwrite.NewPublicID()
	return prefix + id, func(uuid string) (string, error) { return prefix + uuid, nil }, err
}

// CreateDockerfile is CreateDockerfileApplication.
func CreateDockerfile(c *apiwrite.Call, at Place, dockerfile string) (*apiwrite.Record, error) {
	port := application.DockerfilePort(dockerfile)
	if port == "0" {
		port = "80"
	}
	name, rename, err := named("dockerfile-")
	if err != nil {
		return nil, err
	}
	app, err := Persist(c, at, apiwrite.M("name", name, "repository_project_id", 0, "git_repository", "coollabsio/coolify", "git_branch", "main",
		"build_pack", "dockerfile", "dockerfile", dockerfile, "ports_exposes", port, "health_check_enabled", false,
		"source_id", 0, "source_type", apiwrite.ModelOf("github_app").Class), nil, rename)
	if err != nil {
		return nil, err
	}
	return app, application.ReadHealthcheck(c.Unit, app, dockerfile, true)
}

// CreateImage is CreateDockerImageApplication. The digest wins over the tag.
func CreateImage(c *apiwrite.Call, at Place, name, tag, digest string) (*apiwrite.Record, error) {
	switch {
	case apiwrite.Bool(digest):
		name += "@sha256:" + strings.TrimSpace(digest)
	case apiwrite.Bool(tag):
		name += ":" + tag
	default:
		name += ":latest"
	}
	image, version := application.SplitImage(name)
	if strings.HasSuffix(image, "@sha256") {
		version = "sha256-" + version
	}
	first, rename, err := named("docker-image-")
	if err != nil {
		return nil, err
	}
	return Persist(c, at, apiwrite.M("name", first, "repository_project_id", 0, "git_repository", "coollabsio/coolify", "git_branch", "main",
		"build_pack", "dockerimage", "ports_exposes", 80, "docker_registry_image_name", image, "docker_registry_image_tag", version,
		"health_check_enabled", false), nil, rename)
}

// SplitReference is CreateDockerImageApplication::splitReference(): a pasted reference fills the other empty fields.
func SplitReference(name, tag, digest string) (string, string, string) {
	if !apiwrite.Bool(name) || apiwrite.Bool(tag) || apiwrite.Bool(digest) || !strings.ContainsAny(name, ":@") {
		return name, tag, digest
	}
	image, version := application.SplitImage(name)
	if bare, hashed := strings.CutSuffix(image, "@sha256"); hashed {
		return bare, "", version
	}
	if image == name {
		return name, tag, digest
	}
	return image, version, ""
}
