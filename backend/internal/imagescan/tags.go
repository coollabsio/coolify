package imagescan

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/phpvalue"
	"app/internal/vulnerabilities"
)

const maxTags = 10000

var (
	preRelease   = regexp.MustCompile(`(?i)(?:^|[._-])(?:rc|beta|alpha|dev|nightly|edge|preview|canary)[0-9]*(?:$|[._-])`)
	signature    = regexp.MustCompile(`\.(sig|att|sbom)$`)
	versionedTag = regexp.MustCompile(`^([^0-9]*)([0-9]{1,9}(?:\.[0-9]{1,9})*)((?:[-_+].*)?)$`)
	tagPrefix    = regexp.MustCompile(`(?i)[-_.v]$`)
	commitPrefix = regexp.MustCompile(`(?i)^sha[-_]?$`)
)

// version is a tag such as v1.2.3 or 15.0-alpine.
type version struct {
	tag, prefix, suffix string
	parts               []int
}

func parseVersion(tag string) *version {
	if !vulnerabilities.ValidTag(tag) || strings.HasPrefix(tag, "sha256-") || signature.MatchString(tag) || preRelease.MatchString(tag) {
		return nil
	}
	m := versionedTag.FindStringSubmatch(tag)
	if m == nil || m[1] != "" && (!tagPrefix.MatchString(m[1]) || commitPrefix.MatchString(m[1])) {
		return nil
	}
	v := &version{tag: tag, prefix: m[1], suffix: m[3]}
	for part := range strings.SplitSeq(m[2], ".") {
		number, _ := strconv.Atoi(part)
		v.parts = append(v.parts, number)
	}
	return v
}

func (v *version) compare(other *version) int {
	padded := func(parts []int) []int {
		return append(slices.Clone(parts), make([]int, max(len(v.parts), len(other.parts))-len(parts))...)
	}
	return slices.Compare(padded(v.parts), padded(other.parts))
}

// newerTags are tags with the prefix, the suffix and the number of parts of the current one, or empty.
type newerTags struct {
	patch string // The newest one of the same minor version, when it is not the line.
	line  string // The newest one of the same major version.
	major string // The newest one of a higher major version.
}

func selectTags(current *version, tags []string) newerTags {
	var same []*version
	for _, tag := range tags[:min(len(tags), maxTags)] {
		if v := parseVersion(tag); v != nil && v.prefix == current.prefix && v.suffix == current.suffix {
			same = append(same, v)
		}
	}
	size := len(current.parts)
	newest := func(accept func(*version) bool) string {
		var found *version
		for _, v := range same {
			if accept(v) && (found == nil || v.compare(found) > 0) {
				found = v
			}
		}
		if found == nil {
			return ""
		}
		return found.tag
	}
	hasShape := func(v *version) bool { return len(v.parts) == size }
	// Other tags extend a floating one, as 15.4 extends 15.
	floating := slices.ContainsFunc(same, func(v *version) bool { return len(v.parts) > size && slices.Equal(v.parts[:size], current.parts) })

	var found newerTags
	found.line = newest(func(v *version) bool { return hasShape(v) && v.parts[0] == current.parts[0] && v.compare(current) >= 0 })
	if !floating && size >= 3 {
		found.patch = newest(func(v *version) bool {
			return hasShape(v) && slices.Equal(v.parts[:2], current.parts[:2]) && v.compare(current) > 0
		})
	}
	if found.patch == found.line {
		found.patch = ""
	}
	if found.line == current.tag {
		found.line = ""
	}
	higher := func(v *version) bool { return v.parts[0] > current.parts[0] }
	if found.major = newest(func(v *version) bool { return hasShape(v) && higher(v) }); found.major == "" {
		found.major = newest(higher)
	}
	return found
}

// tagLines splits the output of regctl.
func tagLines(text string) []string {
	var tags []string
	for line := range strings.SplitSeq(text, "\n") {
		if line = phpvalue.Trim(line); line != "" {
			tags = append(tags, line)
		}
	}
	return tags
}
