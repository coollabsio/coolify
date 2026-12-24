package gitsource

import (
	"net/url"
	"strings"

	"app/internal/apiwrite"
)

// GitBased is Application::git_based().
func GitBased(app *apiwrite.Record) bool {
	return !filled(app, "dockerfile") && !apiwrite.Bool(app.Get("is_archive_source")) && app.Text("build_pack") != "dockerimage"
}

func filled(app *apiwrite.Record, field string) bool {
	return app.Raw(field) != nil && app.Text(field) != "" && app.Text(field) != "0"
}

// CommitURL is Application::gitCommitLink() for a checked commit. The source can be nil. "" means that there is no link.
func CommitURL(app, source *apiwrite.Record, sha string) string {
	if !GitBased(app) {
		return ""
	}
	repository := app.Text("git_repository")
	path := func(host string) string {
		if strings.Contains(host, "bitbucket") {
			return "/commits/" + sha
		}
		return "/commit/" + sha
	}
	https := HTTPSURL(repository)
	if source != nil && source.Raw("html_url") != nil && app.Raw("git_repository") != nil && app.Raw("git_branch") != nil {
		host := source.Text("html_url")
		if https != "" {
			return strings.TrimSuffix(https, ".git") + path(host)
		}
		if parsed, err := url.Parse(repository); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
			return withoutUser(strings.TrimSuffix(repository, ".git")) + path(host)
		}
		return host + "/" + repository + path(host)
	}
	if https != "" {
		repository = https
	}
	parsed, err := url.Parse(repository)
	if err != nil || parsed.Host == "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	return strings.TrimSuffix(withoutUser(strings.TrimSuffix(repository, ".git")), "/") + path(repository)
}

func withoutUser(text string) string {
	parsed, err := url.Parse(text)
	if err != nil {
		return text
	}
	parsed.User = nil
	return parsed.String()
}

// HooksURL is $application->gitWebhook: the page of the repository with its webhooks, or "".
func HooksURL(app, source *apiwrite.Record) string {
	return repositoryPage(app, source, func(bool) string { return "/settings/hooks" })
}

// CommitsURL is $application->gitCommits: the commits of the branch, or "".
func CommitsURL(app, source *apiwrite.Record) string {
	return repositoryPage(app, source, func(gitea bool) string {
		if gitea {
			return "/commits/branch/" + app.Text("git_branch")
		}
		return "/commits/" + app.Text("git_branch")
	})
}

func repositoryPage(app, source *apiwrite.Record, page func(gitea bool) string) string {
	if !GitBased(app) {
		return ""
	}
	repository := app.Text("git_repository")
	https := HTTPSURL(repository)
	if source != nil && source.Raw("html_url") != nil && app.Raw("git_repository") != nil && app.Raw("git_branch") != nil {
		return sourceRepositoryURL(source, repository, https) + page(source.Model.Type == "gitea_app")
	}
	if https != "" {
		return strings.TrimSuffix(https, ".git") + page(false)
	}
	if repository = credentials.ReplaceAllString(repository, "$1"); !isHTTP(repository) {
		return ""
	}
	return repository
}
