package gitsource

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// Repository is a repository that a source can read.
type Repository struct {
	Path string
	// ID is what the provider returned, which is not always an integer. Webhooks match on it.
	ID any
}

var scpStyle = regexp.MustCompile(`^[A-Za-z0-9._-]+@(\[[0-9A-Fa-f:.]+\]|[^:\[\]]+):(?:\d+/)?(.+)\n?$`)

// HTTPSURL is sshGitUrlToHttps(): "" for a text that is not an SSH git URL.
func HTTPSURL(repository string) string {
	host, path := "", ""
	if strings.HasPrefix(repository, "ssh://") {
		parts, _ := phpvalue.ParseURL(repository)
		host, path = parts.Host, strings.TrimLeft(parts.Path, "/")
	} else if match := scpStyle.FindStringSubmatch(repository); match != nil {
		host, path = phpvalue.Trim(match[1]), strings.TrimLeft(match[2], "/")
	}
	if phpvalue.Trim(host) == "" || path == "" {
		return ""
	}
	return "https://" + host + "/" + path
}

// Slug is gitRepositorySlug().
func Slug(repository string) string {
	if secure := HTTPSURL(repository); secure != "" {
		parts, _ := phpvalue.ParseURL(secure)
		repository = parts.Path
	} else if strings.HasPrefix(repository, "http") || strings.Contains(repository, "github.com") {
		for _, part := range []string{"https://", "http://", "github.com/"} {
			repository = strings.ReplaceAll(repository, part, "")
		}
	}
	return withoutGit(repository)
}

func withoutGit(path string) string { return strings.TrimSuffix(strings.Trim(path, "/"), ".git") }

var (
	flatPath   = regexp.MustCompile(`^[0-9A-Za-z_.-]+/[0-9A-Za-z_.-]+\n?$`)
	nestedPath = regexp.MustCompile(`^[0-9A-Za-z_.-]+(/[0-9A-Za-z_.-]+)+\n?$`)
)

var errOtherHost = errors.New("The repository URL must use the Git source host.")

// repositoryPath takes a path, or a URL on the host of the source.
func repositoryPath(htmlURL, repository string, nested bool) (string, error) {
	if secure := HTTPSURL(repository); secure != "" {
		repository = secure
	}
	if strings.Contains(repository, "://") {
		target, _ := phpvalue.ParseURL(repository)
		source, _ := phpvalue.ParseURL(htmlURL)
		if phpvalue.ASCIILower(target.Host) != phpvalue.ASCIILower(source.Host) {
			return "", errOtherHost
		}
		repository = strings.TrimPrefix(target.Path, strings.TrimRight(source.Path, "/"))
	}
	repository = withoutGit(repository)
	pattern := flatPath
	if nested {
		pattern = nestedPath
	}
	if !pattern.MatchString(repository) || slices.ContainsFunc(strings.Split(repository, "/"), func(part string) bool { return part == "." || part == ".." }) {
		return "", errors.New("Enter the repository path with its owner or group.")
	}
	return repository, nil
}

// LookupGithub is LookupGitAppRepository::github(). An *Error has the status for the API reply.
func (c *Client) LookupGithub(ctx context.Context, g *Github, repository string) (Repository, error) {
	repository = Slug(repository)
	response, err := c.GithubDo(ctx, g, "/repos/"+repository, GithubRequest{Timeout: 20 * time.Second, Retry: retryShort(transient)})
	if err != nil {
		return Repository{}, err
	}
	if limited := c.GithubRateLimit(response); limited != "" {
		return Repository{}, fail(http.StatusTooManyRequests, limited)
	}
	if denied(response.Status) {
		return Repository{}, fail(http.StatusNotFound, "Repository not found or not accessible by the GitHub App.")
	}
	if !response.Successful() {
		return Repository{}, fail(http.StatusBadRequest, "Failed to verify repository access: "+notNull(response.JSON("message")))
	}
	return Repository{repository, field(decode(response), "id", nil)}, nil
}

func notNull(message any) string {
	if text, ok := message.(string); ok {
		return text
	}
	return "Unknown error"
}

// LookupGitlab is LookupGitAppRepository::gitlab(). A nil source gives the 404 of PHP.
func (c *Client) LookupGitlab(ctx context.Context, s *OAuth, repository string) (Repository, error) {
	if s == nil || !s.Connected() {
		return Repository{}, fail(http.StatusNotFound, "GitLab App not found or not connected.")
	}
	path, err := repositoryPath(s.HTMLURL, repository, true)
	if err != nil {
		return Repository{}, fail(http.StatusUnprocessableEntity, "The git_repository must be group/name or a repository URL on the GitLab instance of the source.")
	}
	response, err := c.OAuthGet(ctx, s, "/projects/"+phpvalue.RawURLEncode(path), nil)
	if err != nil {
		return Repository{}, err
	}
	if denied(response.Status) {
		return Repository{}, fail(http.StatusNotFound, "Repository not found or not accessible by the GitLab App.")
	}
	if !response.Successful() {
		return Repository{}, fail(http.StatusBadRequest, "Failed to verify repository access: "+message(response, "Unknown error"))
	}
	body := decode(response)
	return Repository{apiwrite.String(field(body, "path_with_namespace", path)), field(body, "id", nil)}, nil
}

// LookupGitea is LookupGitAppRepository::gitea(). A nil source gives the 404 of PHP.
func (c *Client) LookupGitea(ctx context.Context, s *OAuth, repository string) (Repository, error) {
	if s == nil || !s.Connected() {
		return Repository{}, fail(http.StatusNotFound, "Gitea App not found.")
	}
	path, err := repositoryPath(s.HTMLURL, repository, false)
	if err != nil {
		return Repository{}, fail(http.StatusUnprocessableEntity, "The git_repository must be owner/name or a repository URL on the Gitea instance of the source.")
	}
	return c.giteaRepository(ctx, s, path)
}

func (c *Client) giteaRepository(ctx context.Context, s *OAuth, path string) (Repository, error) {
	response, err := c.OAuthGet(ctx, s, "/repos/"+encodePath(path), nil)
	if err != nil {
		return Repository{}, err
	}
	body := decode(response)
	if denied(response.Status) || response.Successful() && !s.AllowsOwner(apiwrite.String(field(body, "owner.login", nil))) {
		return Repository{}, fail(http.StatusNotFound, "Repository not found or not accessible by the Gitea App.")
	}
	if !response.Successful() {
		return Repository{}, fail(http.StatusBadRequest, "Failed to verify repository access: "+message(response, "Unknown error"))
	}
	return Repository{path, field(body, "id", nil)}, nil
}

// Resolved is a repository whose id is a positive integer.
type Resolved struct {
	Path string
	ID   int64
}

func resolved(path string, id any) (Resolved, error) {
	if n, ok := id.(int64); ok && n > 0 {
		return Resolved{path, n}, nil
	}
	return Resolved{}, fail(0, "The Git source did not return a valid repository ID.")
}

var errNotConnected = fail(http.StatusNotFound, "Git source is not connected.")

// ResolveGithub is resolveGitSourceRepository() for a GitHub App. An error that
// is no *Error is the InvalidArgumentException about the repository path.
func (c *Client) ResolveGithub(ctx context.Context, g *Github, repository string) (Resolved, error) {
	if !g.Connected() {
		return Resolved{}, errNotConnected
	}
	path, err := repositoryPath(g.HTMLURL, repository, false)
	if err != nil {
		return Resolved{}, err
	}
	body, _, err := c.GithubAPI(ctx, g, "repos/"+path, http.MethodGet, nil, true, 20*time.Second)
	if err != nil {
		return Resolved{}, fail(0, "GitHub API call failed. Check the Git source and repository path.")
	}
	return resolved(path, field(body, "id", nil))
}

// ResolveOAuth is resolveGitSourceRepository() for a GitLab or Gitea source.
func (c *Client) ResolveOAuth(ctx context.Context, s *OAuth, repository string) (Resolved, error) {
	if !s.Connected() {
		return Resolved{}, errNotConnected
	}
	path, err := repositoryPath(s.HTMLURL, repository, s.Kind == "gitlab")
	if err != nil {
		return Resolved{}, err
	}
	if s.Kind == "gitea" {
		found, err := c.giteaRepository(ctx, s, path)
		if err != nil {
			if known, ok := errors.AsType[*Error](err); ok && known.Code == http.StatusBadRequest {
				known.Code = 0
			}
			return Resolved{}, err
		}
		return resolved(path, found.ID)
	}
	body, err := c.OAuthAPI(ctx, s, "/projects/"+phpvalue.RawURLEncode(path), http.MethodGet, nil)
	if err != nil {
		return Resolved{}, fail(0, "GitLab API call failed. Check the Git source and repository path.")
	}
	return resolved(path, field(body, "id", nil))
}

// ResolveAt is resolveGitSourceRepository() for the record of a Git App.
func ResolveAt(c *apiwrite.Call, source *apiwrite.Record, repository string) (Resolved, error) {
	client, err := ForCall(c)
	if err != nil {
		return Resolved{}, err
	}
	if source.Model.Type == "github_app" {
		github, err := client.Github(c.Ctx, source.ID())
		if err != nil {
			return Resolved{}, err
		}
		return client.ResolveGithub(c.Ctx, github, repository)
	}
	load := client.Gitlab
	if source.Model.Type == "gitea_app" {
		load = client.Gitea
	}
	connected, err := load(c.Ctx, source.ID())
	if err != nil {
		return Resolved{}, err
	}
	return client.ResolveOAuth(c.Ctx, connected, repository)
}
