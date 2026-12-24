package gitsource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// BrowseGitApp: the repositories and branches that the App of a team can read. The provider must not decide how many
// pages one request loads.
const (
	maxGithubPages = 100
	maxPages       = 50
	pageSize       = 100
	giteaPageSize  = 50
)

func pageQuery(size string, count, page int) url.Values {
	return url.Values{size: {strconv.Itoa(count)}, "page": {strconv.Itoa(page)}}
}

// items are the values of a decoded list or object.
func items(value any) []any {
	if object, ok := value.(*apiwrite.Map); ok {
		var out []any
		for _, key := range object.Keys() {
			out = append(out, object.Get(key))
		}
		return out
	}
	list, _ := value.([]any)
	return list
}

func byName(rank func(name any) string) func(a, b any) int {
	return func(a, b any) int { return phpvalue.Compare(rank(field(a, "name", nil)), rank(field(b, "name", nil))) }
}

func sortBranches(branches []any) []any {
	slices.SortStableFunc(branches, byName(func(name any) string {
		switch name {
		case "main":
			return "0_main"
		case "master":
			return "1_master"
		}
		return "2_" + apiwrite.String(name)
	}))
	return branches
}

// GithubRepositories lists the repositories of an installation by name.
func (c *Client) GithubRepositories(ctx context.Context, g *Github) ([]any, error) {
	var all []any
	for page, total := 1, int64(1); page <= maxGithubPages && int64(len(all)) < total; page++ {
		response, err := c.GithubDo(ctx, g, "/installation/repositories",
			GithubRequest{Query: pageQuery("per_page", pageSize, page), Timeout: 20 * time.Second, Retry: retryShort(transient)})
		if err != nil {
			return nil, err
		}
		if response.Status != http.StatusOK {
			text := c.GithubRateLimit(response)
			if text == "" {
				text = message(response, fmt.Sprintf("HTTP %d", response.Status))
			}
			return nil, errors.New("Failed to load repositories for " + g.Name + " with error: " + text)
		}
		body := decode(response)
		total = apiwrite.Int(field(body, "total_count", nil))
		list := items(field(body, "repositories", nil))
		if total == 0 || len(list) == 0 {
			break
		}
		all = append(all, list...)
	}
	slices.SortStableFunc(all, byName(apiwrite.String))
	return all, nil
}

// GithubBranches lists the branches of a repository: main and master first.
func (c *Client) GithubBranches(ctx context.Context, g *Github, owner, repository string) ([]any, error) {
	var all []any
	for page := 1; page <= maxGithubPages; page++ {
		response, err := c.GithubDo(ctx, g, "/repos/"+owner+"/"+repository+"/branches",
			GithubRequest{Query: pageQuery("per_page", pageSize, page), Timeout: 20 * time.Second, Retry: retryShort(nil)})
		if err != nil {
			return nil, err
		}
		if response.Status != http.StatusOK {
			return nil, errors.New("Failed to load branches of " + owner + "/" + repository + " with error: " + message(response, fmt.Sprintf("HTTP %d", response.Status)))
		}
		list := items(decode(response))
		if all = append(all, list...); len(list) != pageSize {
			break
		}
	}
	return sortBranches(all), nil
}

// pages reads the pages of a list. A failed page ends the list, as in PHP.
func (c *Client) pages(ctx context.Context, s *OAuth, endpoint string, more url.Values) ([]any, error) {
	size, count := "per_page", pageSize
	if s.Kind == "gitea" {
		size, count = "limit", giteaPageSize
	}
	var all []any
	for page := 1; page <= maxPages; page++ {
		query := pageQuery(size, count, page)
		for name, values := range more {
			query[name] = values
		}
		response, err := c.OAuthGet(ctx, s, endpoint, query)
		if err != nil {
			return nil, err
		}
		if !response.Successful() {
			break
		}
		list := items(decode(response))
		if all = append(all, list...); len(list) != count {
			break
		}
	}
	return all, nil
}

// OAuthRepositories lists the repositories of a GitLab or Gitea App by name. groups are the allowed groups of a GitLab App.
func (c *Client) OAuthRepositories(ctx context.Context, s *OAuth, groups string) ([]any, error) {
	endpoint, more := "/user/repos", url.Values(nil)
	allowed := func(repository any) bool {
		return s.AllowsOwner(apiwrite.String(field(repository, "owner.login", nil)))
	}
	if s.Kind == "gitlab" {
		endpoint, more = "/projects", url.Values{"membership": {"true"}, "order_by": {"name"}, "sort": {"asc"}}
		allowed = inGroups(groups)
	}
	all, err := c.pages(ctx, s, endpoint, more)
	all = slices.DeleteFunc(all, func(repository any) bool { return !allowed(repository) })
	slices.SortStableFunc(all, byName(apiwrite.String))
	return all, err
}

func inGroups(names string) func(any) bool {
	if names == "" || names == "0" {
		return func(any) bool { return true }
	}
	var groups []string
	for name := range strings.SplitSeq(names, ",") {
		if name = strings.ToLower(strings.Trim(name, phpSpace)); name != "" && name != "0" {
			groups = append(groups, name)
		}
	}
	return func(repository any) bool {
		path := strings.ToLower(apiwrite.String(field(repository, "namespace.full_path", "")))
		return slices.ContainsFunc(groups, func(group string) bool { return path == group || strings.HasPrefix(path, group+"/") })
	}
}

// OAuthBranches lists the branches of a repository: main and master first. repository is the id of a GitLab project or
// the full name of a Gitea repository.
func (c *Client) OAuthBranches(ctx context.Context, s *OAuth, repository string) ([]any, error) {
	endpoint := "/projects/" + repository + "/repository/branches"
	if s.Kind == "gitea" {
		owner, name, nested := strings.Cut(repository, "/")
		endpoint = "/repos/" + rawURLEncode(owner)
		if nested {
			endpoint += "/" + rawURLEncode(name)
		}
		endpoint += "/branches"
	}
	all, err := c.pages(ctx, s, endpoint, nil)
	return sortBranches(all), err
}
