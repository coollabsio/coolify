package dockerconf

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
)

var unsafeInShell = [][2]string{
	{"`", "backtick (command substitution)"}, {"$(", "command substitution"},
	{"${", "variable substitution with potential command injection"}, {"|", "pipe operator"},
	{"&", "background/AND operator"}, {";", "command separator"}, {"\n", "newline (command separator)"},
	{"\r", "carriage return"}, {"\t", "tab (token separator)"}, {">", "output redirection"}, {"<", "input redirection"},
}

// ShellSafePath is validateShellSafePath().
func ShellSafePath(path, context string) error {
	for _, unsafe := range unsafeInShell {
		if strings.Contains(path, unsafe[0]) {
			return fmt.Errorf("Invalid %s: contains forbidden character '%s' (%s). Shell metacharacters are not allowed for security reasons.", context, unsafe[0], unsafe[1])
		}
	}
	return nil
}

// NormalizePath is normalizeUnixPath().
func NormalizePath(path string) (string, error) {
	if err := ShellSafePath(path, "path"); err != nil {
		return "", err
	}
	if strings.Contains(path, "\x00") {
		return "", errors.New("Invalid path: contains null byte.")
	}
	if strings.Contains(path, `\`) {
		return "", errors.New("Invalid path: backslash directory separators are not allowed.")
	}
	return normalize(path)
}

func normalize(path string) (string, error) {
	absolute := strings.HasPrefix(path, "/")
	var segments []string
	for segment := range strings.SplitSeq(path, "/") {
		switch {
		case segment == "" || segment == ".":
		case segment != "..":
			segments = append(segments, segment)
		case len(segments) > 0 && segments[len(segments)-1] != "..":
			segments = segments[:len(segments)-1]
		case absolute:
			return "", errors.New("Invalid path: resolved path escapes the base directory.")
		default:
			segments = append(segments, segment)
		}
	}
	normalized := strings.Join(segments, "/")
	if absolute {
		return "/" + normalized, nil
	}
	if normalized == "" {
		return ".", nil
	}
	return normalized, nil
}

// HostPath is LocalFileVolume::resolveHostPath(). directory is the one of directories that contains the path, or empty.
// The first directory resolves relative paths.
func HostPath(directories []string, path string) (resolved, directory string, err error) {
	normalized := make([]string, len(directories))
	for i, dir := range directories {
		if normalized[i], err = NormalizePath(dir); err != nil {
			return "", "", err
		}
	}
	path = php.TrimSpace(path)
	if path == "" {
		return "", "", errors.New("Invalid storage path: the path is empty.")
	}
	if strings.HasPrefix(path, "~") {
		return "", "", errors.New("Invalid storage path: use an absolute path instead of ~.")
	}
	if err = ShellSafePath(path, "storage path"); err != nil {
		return "", "", err
	}
	absolute := strings.HasPrefix(path, "/")
	full := path
	if !absolute {
		full = normalized[0] + "/" + path
	}
	if resolved, err = NormalizePath(full); err != nil {
		return "", "", err
	}
	for _, dir := range normalized {
		if resolved == dir || strings.HasPrefix(resolved, dir+"/") {
			return resolved, dir, nil
		}
	}
	segments := strings.Split(path, "/")
	switch {
	case !absolute:
		err = errors.New("Invalid storage path: a relative path must stay inside the resource directory.")
	case slices.Contains(segments, ".") || slices.Contains(segments, ".."):
		err = errors.New("Invalid storage path: '.' and '..' segments are not allowed.")
	case resolved == "/":
		err = errors.New("Invalid storage path: the root directory cannot be mounted.")
	default:
		return resolved, "", nil
	}
	return "", "", err
}

// StoragePath is LocalFileVolume::resolvedFsPath(): a relative path is inside the resource directory.
func StoragePath(directory, path string) string {
	path = php.TrimSpace(path)
	if strings.HasPrefix(path, "/") || strings.HasPrefix(path, "~") {
		return path
	}
	path = strings.TrimLeft(strings.TrimPrefix(path, "."), "/")
	directory = strings.TrimRight(directory, "/")
	if path == "" {
		return directory
	}
	return directory + "/" + path
}

// PreviewStoragePath is StoragePath for the copy of a storage that a preview uses (LocalFileVolume::forPullRequest()).
func PreviewStoragePath(directory string, volume *apiwrite.Record, pullRequest int64) string {
	path := StoragePath(directory, volume.Text("fs_path"))
	if HasPreviewCopy(volume, pullRequest) {
		path += fmt.Sprintf("-pr-%d", pullRequest)
	}
	return path
}

// HasPreviewCopy is LocalFileVolume::isForPullRequest(): the preview has its own copy of the storage.
func HasPreviewCopy(volume *apiwrite.Record, pullRequest int64) bool {
	enabled := volume.Raw("is_preview_suffix_enabled")
	return pullRequest != 0 && (enabled == nil || apiwrite.Bool(enabled))
}
