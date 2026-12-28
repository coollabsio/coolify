package gitsource

import (
	"strings"

	"app/internal/phpvalue"
	"app/models"
)

// InstallURL is getInstallationPath() for the one-time state that the caller saved. name is the name of the GitHub App in
// kebab case.
func InstallURL(app *models.GithubApp, name, state string) string {
	page := app.HTMLURL
	parsed, _ := phpvalue.ParseURL(page)
	host, path := strings.ToLower(parsed.Host), "apps/"+phpvalue.RawURLEncode(name)
	tenant := strings.HasSuffix(host, ".ghe.com") && !strings.HasPrefix(host, "api.")
	organization := strings.Trim(phpvalue.OrEmpty(app.Organization), "/ \t\n\r\x00\x0b")
	switch {
	case strings.TrimSpace(page) != "" && host != "github.com" && !tenant:
		path = "github-" + path
	case tenant && organization != "":
		path = "apps/" + phpvalue.RawURLEncode(organization) + "/" + phpvalue.RawURLEncode(name)
	}
	return strings.TrimRight(page, "/") + "/" + path + "/installations/new?state=" + state
}
