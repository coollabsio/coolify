package gitsource

import (
	"net/url"
	"strings"
)

// SettingsURL is GithubApp::settingsUrl(): the settings page of a GitHub App. page is its html_url.
func SettingsURL(page, organization, name string) string {
	segment := func(text string) string { return strings.ReplaceAll(url.QueryEscape(text), "+", "%20") }
	page = strings.TrimRight(page, "/")
	if organization = strings.Trim(organization, "/ \t\n\r\x00\x0b"); organization != "" {
		page += "/organizations/" + segment(organization)
	}
	return page + "/settings/apps/" + segment(name)
}
