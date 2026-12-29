package dockerconf

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/phpvalue"
)

var repeatedSlash = regexp.MustCompile(`/+`)

// HostFilePath is validateHostFileMountPath(): the absolute path of a file on the server.
func HostFilePath(input, context string) (string, error) {
	if err := ShellSafePath(input, context); err != nil {
		return "", err
	}
	path := repeatedSlash.ReplaceAllString(phpvalue.StrTrim(input), "/")
	switch segments := strings.Split(path, "/"); {
	case strings.Contains(input, "\x00"):
		return "", fmt.Errorf("Invalid %s: contains null byte.", context)
	case strings.Contains(input, `\`):
		return "", fmt.Errorf("Invalid %s: backslash directory separators are not allowed.", context)
	case !strings.HasPrefix(path, "/"):
		return "", fmt.Errorf("Invalid %s: must be an absolute path.", context)
	case strings.HasSuffix(path, "/"):
		return "", fmt.Errorf("Invalid %s: must point to a file, not a directory.", context)
	case slices.Contains(segments, "."), slices.Contains(segments, ".."):
		return "", fmt.Errorf("Invalid %s: relative path segments ('.' or '..') are not allowed.", context)
	}
	return NormalizePath(path)
}
