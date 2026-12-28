package gitsource

import (
	"strings"

	"app/internal/phpvalue"
)

// SettingsURL is GithubApp::settingsUrl(): the settings page of a GitHub App. page is its html_url.
func SettingsURL(page, organization, name string) string {
	page = strings.TrimRight(page, "/")
	if organization = strings.Trim(organization, "/ \t\n\r\x00\x0b"); organization != "" {
		page += "/organizations/" + phpvalue.RawURLEncode(organization)
	}
	return page + "/settings/apps/" + phpvalue.RawURLEncode(name)
}
