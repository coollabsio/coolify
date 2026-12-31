// Package gitevents reads the events and the changed files of Git providers, and decides which of them deploy.
package gitevents

import (
	"regexp"
	"strings"

	"app/internal/apiwrite"
	_ "app/internal/application" // WatchPaths saves an application.
	"app/internal/phpvalue"
	"app/models"
)

// WatchPaths is Application::isWatchPathsTriggered(). Like PHP, it first saves
// the normalized form of old watch paths. Call it only when the application has some.
func WatchPaths(u *apiwrite.Unit, app *models.Application, files []string) (bool, error) {
	stored := phpvalue.OrEmpty(app.WatchPaths)
	normalized := NormalizeWatchPaths(stored)
	if normalized != stored {
		if err := models.Update(u.Ctx, app, apiwrite.M("watch_paths", normalized)); err != nil {
			return false, err
		}
	}
	return MatchesWatchPaths(files, normalized), nil
}

// MatchesWatchPaths tells whether a changed file matches normalized watch paths.
func MatchesWatchPaths(files []string, normalized string) bool {
	return matchPaths(files, strings.Split(normalized, "\n"))
}

// NormalizeWatchPaths removes empty lines and slashes at the start.
func NormalizeWatchPaths(value string) string {
	kept := []string{}
	for path := range strings.SplitSeq(value, "\n") {
		path = phpvalue.Trim(path)
		if rest, negated := strings.CutPrefix(path, "!"); negated {
			path = "!" + strings.TrimLeft(phpvalue.Trim(rest), "/")
		} else {
			path = strings.TrimLeft(path, "/")
		}
		if path != "" {
			kept = append(kept, path)
		}
	}
	return phpvalue.Trim(strings.Join(kept, "\n"))
}

// matchPaths reports whether matchPaths() keeps a file. The last matching pattern
// decides. A file without a match counts only when every pattern excludes.
func matchPaths(files, patterns []string) bool {
	type rule struct {
		match   *regexp.Regexp
		include bool
	}
	rules, onlyExclusions := []rule{}, true
	for _, pattern := range patterns {
		pattern = phpvalue.Trim(pattern)
		glob, excluded := strings.CutPrefix(pattern, "!")
		onlyExclusions = onlyExclusions && excluded
		if pattern == "" || pattern == "0" {
			continue
		}
		// An invalid pattern matches nothing.
		if re, err := regexp.Compile(globRegex(glob)); err == nil {
			rules = append(rules, rule{re, !excluded})
		}
	}
	for _, file := range files {
		included, subject := onlyExclusions, latin1(file)
		for _, r := range rules {
			if r.match.MatchString(subject) {
				included = r.include
			}
		}
		if included {
			return true
		}
	}
	return false
}

// latin1 maps each byte to one character, because the PHP pattern works on bytes.
func latin1(s string) string {
	out := make([]rune, len(s))
	for i := range len(s) {
		out[i] = rune(s[i])
	}
	return string(out)
}

// globRegex is Application::globToRegex().
func globRegex(glob string) string {
	var out strings.Builder
	group := false
	at := func(i int) byte {
		if i < len(glob) {
			return glob[i]
		}
		return 0
	}
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; c {
		case '*':
			if at(i+1) != '*' {
				out.WriteString("[^/]*")
				continue
			}
			out.WriteString(".*")
			if i++; at(i+1) == '/' {
				i++
			}
		case '?':
			out.WriteString("[^/]")
		case '[':
			if !group && !strings.Contains(glob[i+1:], "]") {
				out.WriteString(`\[`)
				continue
			}
			group = true
			out.WriteByte('[')
			if next := at(i + 1); next == '!' || next == '^' {
				out.WriteByte('^')
				i++
			}
		case ']':
			if group {
				out.WriteByte(']')
			} else {
				out.WriteString(`\]`)
			}
			group = false
		case '.', '(', ')', '+', '{', '}', '$', '^', '|', '#', '\\':
			out.WriteByte('\\')
			out.WriteByte(c)
		default:
			out.WriteString(latin1(string([]byte{c})))
		}
	}
	return `\A(?:` + out.String() + `)\n?\z`
}
