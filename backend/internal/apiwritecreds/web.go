package apiwritecreds

// GithubAPIURL is githubApiUrlFromHtmlUrl().
func GithubAPIURL(html string) (string, error) { return githubAPIURL(html) }

// NormalizeOrganization is normalizeGithubOrganization().
func NormalizeOrganization(value any) (any, error) { return normalizeOrganization(value) }

// RandomToken is Str::random().
func RandomToken(length int) string { return randomToken(length) }
