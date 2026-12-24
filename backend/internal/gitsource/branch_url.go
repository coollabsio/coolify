package gitsource

import (
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phpvalue"
)

var credentials = regexp.MustCompile(`(?i)^(https?://)[^/@\s]*@`)

// BranchURL is $application->gitBranchLocation of a git based application. The source can be nil. "" means null.
func BranchURL(app, source *apiwrite.Record) string {
	repository, directory := app.Text("git_repository"), "/"
	if app.Raw("base_directory") != nil {
		directory = app.Text("base_directory")
	}
	tree := "/tree/"
	if strings.Contains(repository, "bitbucket") {
		tree = "/src/"
	}
	at := app.Text("git_branch") + directory
	https := HTTPSURL(repository)
	if source != nil && source.Raw("html_url") != nil && app.Raw("git_repository") != nil && app.Raw("git_branch") != nil {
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
