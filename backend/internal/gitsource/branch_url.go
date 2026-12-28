package gitsource

import (
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/models"
)

var credentials = regexp.MustCompile(`(?i)^(https?://)[^/@\s]*@`)

// BranchURL is $application->gitBranchLocation of a git based application. The source can be nil. "" means null.
func BranchURL(app *models.Application, source *apiwrite.Record) string {
	repository, tree := app.GitRepository, "/tree/"
	if strings.Contains(repository, "bitbucket") {
		tree = "/src/"
	}
	at := app.GitBranch + app.BaseDirectory
	https := HTTPSURL(repository)
	if source != nil && source.Raw("html_url") != nil {
		if source.Model.Type == "gitea_app" {
			tree = "/src/branch/"
		}
		return sourceRepositoryURL(source, repository, https) + tree + at
	}
	if https != "" {
		return strings.TrimSuffix(https, ".git") + tree + at
	}
	repository = credentials.ReplaceAllString(repository, "$1")
	if !isHTTP(repository) {
		return ""
	}
	return repository
}

func isHTTP(repository string) bool {
	parts, ok := phpvalue.ParseURL(repository)
	return ok && (parts.Scheme == "http" || parts.Scheme == "https")
}

// sourceRepositoryURL is Application::sourceRepositoryUrl().
func sourceRepositoryURL(source *apiwrite.Record, repository, https string) string {
	if https != "" {
		return strings.TrimSuffix(https, ".git")
	}
	if isHTTP(repository) {
		if parsed, err := php.NewURL(strings.TrimSuffix(repository, ".git")); err == nil {
			return parsed.WithoutUser().String()
		}
	}
	return source.Text("html_url") + "/" + repository
}
