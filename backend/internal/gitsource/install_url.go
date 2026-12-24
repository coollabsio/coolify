package gitsource

import (
	"net/url"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// InstallURL is getInstallationPath() for the one-time state that the caller saved. name is the name of the GitHub App in
// kebab case.
func InstallURL(app *apiwrite.Record, name, state string) string {
	segment := func(text string) string { return strings.ReplaceAll(url.QueryEscape(text), "+", "%20") }
	page := app.Text("html_url")
	parsed, _ := phpvalue.ParseURL(page)
	host, path := strings.ToLower(parsed.Host), "apps/"+segment(name)
	tenant := strings.HasSuffix(host, ".ghe.com") && !strings.HasPrefix(host, "api.")
	organization := strings.Trim(app.Text("organization"), "/ \t\n\r\x00\x0b")
	switch {
	case strings.TrimSpace(page) != "" && host != "github.com" && !tenant:
		path = "github-" + path
	case tenant && organization != "":
		path = "apps/" + segment(organization) + "/" + segment(name)
	}
	return strings.TrimRight(page, "/") + "/" + path + "/installations/new?state=" + state
}
