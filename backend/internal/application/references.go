package application

import (
	"regexp"
	"strconv"
	"strings"
)

var digest = regexp.MustCompile(`(?i)^(.+)@sha256:([a-f0-9]{64})\n?$`)

var sha256Hash = regexp.MustCompile(`(?i)^[a-f0-9]{64}\n?$`)

var exposeInstruction = regexp.MustCompile(`(?im)^[ \t]*EXPOSE[ \t]+(\S+)`)

var leadingInt = regexp.MustCompile(`^[+-]?[0-9]+`)

// ExposedPort is get_port_from_dockerfile(), or "80" for a Dockerfile without EXPOSE.
func ExposedPort(dockerfile string) string {
	if port := DetectPort(dockerfile); port != "" {
		return port
	}
	return "80"
}

// DetectPort returns the first positive EXPOSE argument, or an empty string.
func DetectPort(dockerfile string) string {
	match := exposeInstruction.FindStringSubmatch(dockerfile)
	if match == nil {
		return ""
	}
	port, _ := strconv.Atoi(leadingInt.FindString(match[1]))
	if port <= 0 {
		return ""
	}
	return strconv.Itoa(port)
}

// SplitImage is DockerImageParser: the name with its registry and the tag. The
// name of a digest gets "@sha256", and its tag is the hash.
func SplitImage(image string) (name, tag string) {
	hashed := false
	name, tag = image, "latest"
	if match := digest.FindStringSubmatch(image); match != nil {
		name, tag, hashed = match[1], match[2], true
	} else if start := strings.LastIndexByte(image, '/') + 1; strings.Contains(image[start:], ":") {
		colon := start + strings.IndexByte(image[start:], ':')
		name, tag = image[:colon], image[colon+1:]
		hashed = sha256Hash.MatchString(tag)
	}
	if hashed && !strings.HasSuffix(name, "@sha256") {
		name += "@sha256"
	}
	return name, tag
}
