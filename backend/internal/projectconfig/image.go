package projectconfig

import (
	"encoding/base64"
	"regexp"
	"strings"
)

var majorVersion = regexp.MustCompile(`^v?(\d+)`)

// sameMajor tells whether two images have the same repository and the same major version.
func sameMajor(from, to string) bool {
	repository, tag := splitImage(from)
	otherRepository, otherTag := splitImage(to)
	before, after := majorVersion.FindStringSubmatch(tag), majorVersion.FindStringSubmatch(otherTag)
	return repository == otherRepository && before != nil && after != nil && before[1] == after[1]
}

func splitImage(image string) (repository, tag string) {
	image, _, _ = strings.Cut(image, "@")
	colon := strings.LastIndexByte(image, ':')
	if colon < 0 || colon < strings.LastIndexByte(image, '/') {
		return image, "latest"
	}
	return image[:colon], image[colon+1:]
}

func base64Text(value string) string { return base64.StdEncoding.EncodeToString([]byte(value)) }
