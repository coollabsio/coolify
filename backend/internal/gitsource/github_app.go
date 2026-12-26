package gitsource

import (
	"errors"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// OrganizationOf is normalizeGithubOrganization(), which accepts only
// text, as its parameter type does.
func OrganizationOf(value any) (any, error) {
	switch value.(type) {
	case []any, *apiwrite.Map:
		return nil, errors.New("the organization must be text")
	}
	if apiwrite.Blank(value) {
		return nil, nil
	}
	return strings.Trim(apiwrite.String(value), "/ \t\n\r\x00\x0b"), nil
}

// APIURLOfGithub is githubApiUrlFromHtmlUrl().
func APIURLOfGithub(html string) (string, error) {
	parts, ok := phpvalue.ParseURL(html)
	host := strings.ToLower(parts.Host)
	switch {
	case !ok || phpvalue.Trim(host) == "" || phpvalue.Trim(parts.Scheme) == "":
		return "", errors.New("the GitHub URL needs a scheme and a host")
	case host == "github.com":
		return "https://api.github.com", nil
	case strings.HasSuffix(host, ".ghe.com") && !strings.HasPrefix(host, "api."):
		return "https://api." + host, nil
	}
	origin := parts.Scheme + "://" + host
	if parts.Port != 0 {
		origin += ":" + strconv.Itoa(parts.Port)
	}
	return origin + "/api/v3", nil
}

// GithubAPIURL is githubApiUrlFromHtmlUrl().
func GithubAPIURL(html string) (string, error) { return APIURLOfGithub(html) }

// NormalizeOrganization is normalizeGithubOrganization().
func NormalizeOrganization(value any) (any, error) { return OrganizationOf(value) }
