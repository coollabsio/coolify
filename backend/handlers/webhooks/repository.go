package webhooks

import (
	"regexp"
	"strings"

	"app/internal/gitevents"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

var (
	fullNamePattern = regexp.MustCompile(`\A~?[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+\z`)
	gitSuffix       = regexp.MustCompile(`(?i)\.git\z`)
	scpStyle        = regexp.MustCompile(`^[A-Za-z0-9._-]+@(\[[0-9A-Fa-f:.]+\]|[^:\[\]]+):(?:\d+/)?(.+)\n?$`)
)

// fullName is manualWebhookRepositoryFullName(). "" is an invalid name.
func fullName(value any) string {
	name := strings.Trim(gitevents.Text(value), " \t\n\r\x00\v/")
	if !fullNamePattern.MatchString(name) {
		return ""
	}
	if name = normalizePath(name); strings.HasSuffix(name, "/") {
		return ""
	}
	return name
}

func normalizePath(path string) string {
	path = phpvalue.Trim(path)
	// strtok() skips the delimiters at the start.
	if first, _, _ := strings.Cut(strings.ReplaceAll(strings.TrimLeft(path, "?#"), "#", "?"), "?"); first != "" && first != "0" {
		path = first
	}
	return gitSuffix.ReplaceAllString(strings.Trim(path, "/"), "")
}

// repositoryMatches is manualWebhookRepositoryMatches().
func repositoryMatches(stored any, name string) bool {
	repository := phpvalue.Trim(gitevents.Text(stored))
	if repository == "" {
		return false
	}
	path := repository
	if parts, ok := phpvalue.ParseURL(repository); ok && parts.Scheme != "" {
		path = parts.Path
	} else if match := scpStyle.FindStringSubmatch(repository); match != nil && phpvalue.Trim(match[1]) != "" && strings.TrimLeft(match[2], "/") != "" {
		path = strings.TrimLeft(match[2], "/")
	}
	if path == "" {
		return false
	}
	path, name = strings.ToLower(normalizePath(path)), strings.ToLower(name)
	return path == name || strings.HasSuffix(path, "/"+name)
}

// applications is manualWebhookApplications(). where limits the branch and
// starts at $1. The name comes from an unsigned payload, so the database already
// matches it at the boundaries of the repository path.
func (d *delivery) applications(name string, where sqltext.SQL, args ...any) ([]*models.Application, error) {
	like := strings.ReplaceAll(strings.ToLower(name), "_", `\_`)
	patterns := []string{}
	for _, before := range []string{"", "%/", "%:"} {
		patterns = append(patterns, before+like, before+like+".git")
	}
	if where != "" {
		where += " AND "
	}
	args = append(args, patterns)
	found, err := models.List[models.Application](d.Ctx, "id", where+`build_pack<>'dockerimage' AND (dockerfile IS NULL OR dockerfile='')
 AND RTRIM(LOWER(git_repository),'/') LIKE ANY(`+sqltext.Param(len(args))+`)`, args...)
	out := []*models.Application{}
	for _, app := range found {
		if repositoryMatches(app.GitRepository, name) {
			out = append(out, app)
		}
	}
	return out, err
}
