package application

import (
	"regexp"
	"strconv"
	"strings"

	"app/internal/compose/php"
)

// ExposedPort is get_port_from_dockerfile(), or "80" for a Dockerfile without EXPOSE.
func ExposedPort(dockerfile string) string { return DockerfilePort(dockerfile) }

var digest = regexp.MustCompile(`(?i)^(.+)@sha256:([a-f0-9]{64})\n?$`)

var sha256Hash = regexp.MustCompile(`(?i)^[a-f0-9]{64}\n?$`)

var leadingInt = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?[0-9]+`)

// DockerfilePort is get_port_from_dockerfile(), or 80 without EXPOSE.
func DockerfilePort(dockerfile string) string {
	for line := range strings.SplitSeq(dockerfile, "\n") {
		line = php.TrimSpace(line)
		if !strings.HasPrefix(line, "EXPOSE") {
			continue
		}
		port, _ := strconv.Atoi(php.TrimSpace(leadingInt.FindString(php.TrimSpace(strings.ReplaceAll(line, "EXPOSE", "")))))
		return strconv.Itoa(port)
	}
	return "80"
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
