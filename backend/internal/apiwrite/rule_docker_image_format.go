package apiwrite

import (
	"regexp"
	"strings"
)

var (
	wrongDigest = regexp.MustCompile(`(?i):sha256?:`)
	imageDigest = regexp.MustCompile(`(?i)\A(.+)@sha256:([a-f0-9]{64})\z`)
)

// DockerImageFormat is App\Rules\DockerImageFormat without variables in the tag.
func DockerImageFormat(_ *Validation, _ string, value any) []string {
	return dockerImageFormat(value, "DOCKER_IMAGE_LITERAL_TAG_PATTERN")
}

// DockerImageFormatWithVariables is DockerImageFormat(allowVariableTag: true).
func DockerImageFormatWithVariables(_ *Validation, _ string, value any) []string {
	return dockerImageFormat(value, "DOCKER_IMAGE_TAG_PATTERN")
}

func dockerImageFormat(value any, tagPattern string) []string {
	const invalid = "The :attribute format is invalid. Use image:tag or image@sha256:hash format."
	text, ok := value.(string)
	if !ok {
		return []string{invalid}
	}
	if wrongDigest.MatchString(text) {
		return []string{"The :attribute must use @ before sha256 digest (e.g., image@sha256:hash, not image:sha256:hash)."}
	}
	name, tag := text, ""
	if match := imageDigest.FindStringSubmatch(text); match != nil {
		name = match[1]
	} else if start := strings.LastIndex(text, "/") + 1; strings.Contains(text[start:], ":") {
		colon := start + strings.Index(text[start:], ":")
		name, tag = text[:colon], text[colon+1:]
	}
	if !Blank(name) && !PatternOf("DOCKER_IMAGE_NAME_PATTERN").Match(name) || !Blank(tag) && !PatternOf(tagPattern).Match(tag) {
		return []string{invalid}
	}
	return nil
}
