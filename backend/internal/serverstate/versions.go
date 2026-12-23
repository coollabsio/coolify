package serverstate

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var versionNumber = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?`)

// ParseVersion is parseDockerEngineVersion(): "major.minor.patch", or "" when the text has no version.
func ParseVersion(raw string) string {
	parts := strings.Split(versionNumber.FindString(raw), ".")
	if len(parts) < 2 {
		return ""
	}
	parts = append(parts, "0")[:3]
	for i := range parts {
		n, _ := strconv.Atoi(parts[i])
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ".")
}

// DockerVersion is dockerEngineVersionFromJson(). found tells whether the JSON has a server version at all.
func DockerVersion(raw string) (version string, found bool) {
	var info struct{ Server map[string]any }
	if json.Unmarshal([]byte(raw), &info) != nil || info.Server["Version"] == nil {
		return "", false
	}
	text, _ := info.Server["Version"].(string)
	return ParseVersion(text), true
}
