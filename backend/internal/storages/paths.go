package storages

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
)

// MountPath is validateFileMountPath().
func MountPath(input, context string) (string, error) { return CleanMountPath(input, context) }

// HostPath is LocalFileVolume::resolveHostPath().
func HostPath(directory, input, context string) (string, error) {
	return ResolveHostPath(directory, input, context)
}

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

// CleanMountPath is validateFileMountPath().
func CleanMountPath(input, context string) (string, error) {
	if err := safePath(input, context, " Null bytes are not allowed in file mount paths for security reasons."); err != nil {
		return "", err
	}
	path := slashes.ReplaceAllString("/"+strings.TrimLeft(apiwrite.Trim(input), "/"), "/")
	return path, withoutDots(path, context)
}

// ResolveHostPath is LocalFileVolume::resolveHostPath().
func ResolveHostPath(directory, input, context string) (string, error) {
	path, _, err := dockerconf.HostPath([]string{directory}, input)
	if err != nil {
		if rest, ok := strings.CutPrefix(err.Error(), "Invalid storage path: "); ok {
			err = errors.New("Invalid " + context + ": " + rest)
		}
	}
	return path, err
}
