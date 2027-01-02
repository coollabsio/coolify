package compose

import (
	"regexp"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// parsedVolume is "source:target:mode" of the short volume syntax.
type parsedVolume struct{ source, target, mode string }

// splitVolume splits the short volume syntax at each ":" outside a variable.
func splitVolume(volume string) (parts []string) {
	volume = phpvalue.Trim(volume)
	start, depth := 0, 0
	for i := 0; i < len(volume); i++ {
		switch {
		case strings.HasPrefix(volume[i:], "${"):
			depth++
			i++
		case volume[i] == '}' && depth > 0:
			depth--
		case volume[i] == ':' && depth == 0 && (i != 1 || volume[0] == '_' || !isNameStart(volume[0])): // "C:" is a drive
			parts = append(parts, volume[start:i])
			start = i + 1
		}
	}
	return append(parts, volume[start:])
}

// isAnonymousVolume is isComposeAnonymousVolume(): the volume has a container path, but no volume name and no host path.
// Before compose_parsing_version 6, the parsers mount the host directory with the same path for the short syntax,
// and the shared volume "{uuid}_" for the long syntax. target is the container path with the values of its variables.
func isAnonymousVolume(volume any, target string) bool {
	switch volume := volume.(type) {
	case string:
		return len(splitVolume(volume)) == 1 && strings.HasPrefix(target, "/") && !strings.Contains(target, ":")
	case *php.Array:
		return volume.Get("type") == "volume" && php.Blank(volume.Get("source"))
	}
	return false
}

// parseVolume is parseDockerVolumeString(). It also checks each part.
func parseVolume(volume string) parsedVolume {
	parts := splitVolume(volume)
	for _, part := range parts {
		if part == "" || len(parts) > 3 {
			fail("Invalid Docker volume definition.")
		}
	}
	parsed := parsedVolume{source: parts[0], target: parts[0]}
	if len(parts) > 1 {
		parsed.target = parts[1]
	}
	checkBindSource(parsed.source)
	checkVolumeTarget(parsed.target, volumeStringPrefix)
	if len(parts) > 2 {
		parsed.mode = parts[2]
		if !volumeModePattern.MatchString(parsed.mode) {
			fail("Invalid Docker volume mode.")
		}
	}
	return parsed
}

func (v parsedVolume) String() string {
	if v.mode == "" {
		return v.source + ":" + v.target
	}
	return v.source + ":" + v.target + ":" + v.mode
}

// isLocalPath is sourceIsLocal().
func isLocalPath(source string) bool {
	if strings.HasPrefix(source, "$") {
		return strings.Contains(source, "/")
	}
	return hasAnyPrefix(source, "./", "/", "~", "..")
}

var (
	volumeNameDefault = regexp.MustCompile(`^\$\{(` + namePattern + `):-([^{}]*)\}\n?$`)
	pathOperation     = regexp.MustCompile(`(?s)^(` + namePattern + `)(:-|-|:\+|\+)(.+)$`)
	previewSuffix     = regexp.MustCompile(`^-pr-\d+\n?$`)
)

// namedSource is composeNamedVolumeSource(): the default of "${NAME:-default}".
func namedSource(source string) string {
	match := volumeNameDefault.FindStringSubmatch(source)
	switch {
	case match == nil:
		return source
	case match[2] != "":
		return match[2]
	}
	return "${" + match[1] + "}"
}

// legacyLocalPath is legacyReplaceLocalSource().
func legacyLocalPath(source, directory string) string {
	for _, prefix := range []string{".", "~", ".."} {
		if rest, ok := strings.CutPrefix(source, prefix); ok {
			source = directory + rest
		}
	}
	if source != "/" {
		source = strings.TrimSuffix(source, "/")
	}
	return source
}

// localPath is replaceLocalSource(): the path on the server for a path that is relative to the Compose file.
func localPath(source, directory string) string {
	if strings.HasPrefix(source, "${") {
		if end := interpolationEnd(source, 2); end > 0 {
			if match := pathOperation.FindStringSubmatch(source[2 : end-1]); match != nil {
				return "${" + match[1] + match[2] + localPath(match[3], directory) + "}" + source[end:]
			}
		}
	}
	if !strings.Contains("/"+source+"/", "/../") {
		return legacyLocalPath(source, directory)
	}
	path := source
	if rest, ok := strings.CutPrefix(path, "~"); ok {
		path = directory + rest
	} else if !strings.HasPrefix(path, "/") {
		path = directory + "/" + path
	}
	var segments []string
	for segment := range strings.SplitSeq(path, "/") {
		switch segment {
		case "", ".":
		case "..":
			if len(segments) == 0 {
				fail("Volume source %s resolves to a path above /. Remove some ../ segments.", source)
			}
			segments = segments[:len(segments)-1]
		default:
			segments = append(segments, segment)
		}
	}
	resolved := "/" + strings.Join(segments, "/")
	checkShellSafe(resolved, "volume source")
	return resolved
}

// isSameOrPreview tells whether path is base or base with a "-pr-<number>" suffix.
func isSameOrPreview(path, base string) bool {
	rest, ok := strings.CutPrefix(path, base)
	return ok && (rest == "" || rest == "\n" || previewSuffix.MatchString(rest))
}

// bindPath is resolveComposeBindSource(). A storage that an older version saved keeps its path.
func bindPath(source, directory string, saved *string) string {
	legacy := legacyLocalPath(source, directory)
	if saved != nil && isSameOrPreview(*saved, legacy) {
		return legacy
	}
	return localPath(source, directory)
}

// longBind is composeLongBindVolume(): the keys of the long syntax that Docker Compose accepts for a bind.
func longBind(volume *php.Array, source string) *php.Array {
	volume = volume.Filter(func(key, _ any) bool {
		switch name := php.String(key); name {
		case "type", "source", "target", "read_only", "consistency", "bind":
			return true
		default:
			return strings.HasPrefix(name, "x-")
		}
	})
	target := text(volume.Get("target"))
	for _, mode := range []string{":ro", ":rw"} {
		if path, ok := strings.CutSuffix(target, mode); ok && path != "" && !strings.Contains(path, "\n") {
			volume.Set("target", path)
			if volume.Get("read_only") == nil {
				volume.Set("read_only", mode == ":ro")
			}
		}
	}
	volume.Set("source", source)
	bind := php.NewArray()
	if existing := volume.Array("bind"); existing != nil {
		bind = existing.Clone()
	}
	if bind.Get("create_host_path") == nil {
		bind.Set("create_host_path", true)
	}
	volume.Set("bind", bind)
	return volume
}

// keepsMissingHostPath is composeBindKeepsMissingHostPath().
func keepsMissingHostPath(volume any) bool {
	array, ok := volume.(*php.Array)
	return ok && get(array, "bind", "create_host_path") == false && !array.Has("content")
}

func previewName(name string, pullRequest int) string {
	if pullRequest == 0 {
		return name
	}
	return name + "-pr-" + php.String(pullRequest)
}
