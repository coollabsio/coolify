package workload

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/models"
)

// parsedImage has the parts of an image name as the registry needs them.
type parsedImage struct{ registry, repository, reference string }

// QualifiedImage adds what Podman does not add itself: the registry docker.io and the tag latest.
func QualifiedImage(image string) (string, error) {
	image = strings.TrimSpace(image)
	if image == "" {
		return "", refuse("The Docker image is required.")
	}
	if name, digest, found := strings.Cut(image, "@"); found { // The digest wins over a tag.
		image = withoutTag(name) + "@" + digest
	}
	if failed := apiwrite.DockerImageFormat(nil, "", image); len(failed) > 0 {
		return "", refuse("%s", strings.ReplaceAll(failed[0], ":attribute", "image"))
	}
	if first, _, found := strings.Cut(image, "/"); !found {
		image = "docker.io/library/" + image
	} else if !strings.ContainsAny(first, ".:") && first != "localhost" {
		image = "docker.io/" + image
	}
	if base := image[strings.LastIndex(image, "/")+1:]; !strings.ContainsAny(base, ":@") {
		image += ":latest"
	}
	return image, nil
}

func parseImage(qualified string) parsedImage {
	registry, rest, _ := strings.Cut(qualified, "/")
	if repository, digest, found := strings.Cut(rest, "@"); found {
		return parsedImage{registry, withoutTag(repository), digest}
	}
	repository := withoutTag(rest)
	return parsedImage{registry, repository, strings.TrimPrefix(strings.TrimPrefix(rest, repository), ":")}
}

func withoutTag(repository string) string {
	if colon := strings.LastIndex(repository, ":"); colon > strings.LastIndex(repository, "/") {
		return repository[:colon]
	}
	return repository
}

var notInName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// defaultName is the last part of the repository: "ghcr.io/acme/api@sha256:…" becomes "api".
func defaultName(image string) string {
	repository, _, _ := strings.Cut(image, "@")
	repository = withoutTag(repository)
	name := strings.ToLower(notInName.ReplaceAllString(repository[strings.LastIndex(repository, "/")+1:], "-"))
	name = strings.Trim(name, "-._")
	switch {
	case name == "":
		return "application"
	case len(name) < 3: // An application name needs three characters.
		return name + "-app"
	}
	return name[:min(len(name), 200)]
}

func uniqueName(ctx context.Context, environment int64, name string) (string, error) {
	candidate := name
	for i := 2; ; i++ {
		condition := "environment_id=$1 AND lower(name)=lower($2)"
		cluster, err := models.Exists[models.NodeWorkload](ctx, condition, environment, candidate)
		if err != nil {
			return "", err
		}
		application, err := models.Exists[models.Application](ctx, condition+" AND deleted_at IS NULL", environment, candidate)
		if err != nil {
			return "", err
		}
		if !cluster && !application {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%d", name, i)
	}
}

func checkName(name string) error {
	if length := utf8.RuneCountInString(name); length < 3 || length > 255 {
		return refuse("The name must have 3 to 255 characters.")
	}
	if !apiwrite.PatternOf("NAME_PATTERN").Match(name) {
		return refuse("The name has characters that are not allowed.")
	}
	return nil
}
