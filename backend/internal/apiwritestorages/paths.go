package apiwritestorages

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
)

var slashes = regexp.MustCompile(`/+`)

func safePath(input, context, nullByte string) error {
	if err := dockerconf.ShellSafePath(input, context); err != nil {
		return err
	}
	if strings.Contains(input, "\x00") {
		return fmt.Errorf("Invalid %s: contains null byte.%s", context, nullByte)
	}
	if strings.Contains(input, `\`) {
		return fmt.Errorf("Invalid %s: backslash directory separators are not allowed.", context)
	}
	return nil
}

func withoutDots(path, context string) error {
	if segments := strings.Split(path, "/"); slices.Contains(segments, ".") || slices.Contains(segments, "..") {
		return fmt.Errorf("Invalid %s: relative path segments ('.' or '..') are not allowed.", context)
	}
	return nil
}

// mountPath is validateFileMountPath().
func mountPath(input, context string) (string, error) {
	if err := safePath(input, context, " Null bytes are not allowed in file mount paths for security reasons."); err != nil {
		return "", err
	}
	path := slashes.ReplaceAllString("/"+strings.TrimLeft(apiwrite.Trim(input), "/"), "/")
	return path, withoutDots(path, context)
}

// hostFilePath is validateHostFileMountPath().
func hostFilePath(input, context string) (string, error) {
	if err := safePath(input, context, ""); err != nil {
		return "", err
	}
	path := slashes.ReplaceAllString(apiwrite.Trim(input), "/")
	if !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("Invalid %s: must be an absolute path.", context)
	}
	if strings.HasSuffix(path, "/") {
		return "", fmt.Errorf("Invalid %s: must point to a file, not a directory.", context)
	}
	if err := withoutDots(path, context); err != nil {
		return "", err
	}
	return dockerconf.NormalizePath(path)
}

// hostPath is LocalFileVolume::resolveHostPath().
func hostPath(directory, input, context string) (string, error) {
	path, _, err := dockerconf.HostPath([]string{directory}, input)
	if err != nil {
		if rest, ok := strings.CutPrefix(err.Error(), "Invalid storage path: "); ok {
			err = errors.New("Invalid " + context + ": " + rest)
		}
	}
	return path, err
}
