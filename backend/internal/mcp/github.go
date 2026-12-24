package mcp

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/gitsource"
	"app/internal/outbound"
)

func init() {
	register("list_github_repositories", "read", listRepositories)
	register("list_github_branches", "read", listBranches)
}

const githubPages, githubPageSize = 20, 100

// githubApp finds a source that the team can use.
func (c *call) githubApp(uuid string) (*gitsource.Client, *gitsource.Github, *response, error) {
	found, err := c.one("SELECT id FROM github_apps WHERE uuid=$1 AND (team_id=$2 OR is_system_wide)", uuid, c.p.TeamID)
	if err != nil {
		return nil, nil, nil, err
	}
	if found == nil {
		refused, err := c.missing("GitHub app", uuid)
		return nil, nil, refused, err
	}
	acting := c.s.Write.ActingAsToken(c.r, c.p)
	client := gitsource.ForJob(acting, acting.HTTP, acting.Remote.Cache)
	source, err := client.Github(c.ctx, found.Get("id").(int64))
	return client, source, nil, err
}

func hasInstallation(g *gitsource.Github) bool {
	return g.AppID.Valid && g.InstallationID.Valid && g.PrivateKeyID.Valid
}

// githubPagesOf reads all pages of a list. failed is the text for the client.
func (c *call) githubPagesOf(client *gitsource.Client, source *gitsource.Github, path, key, missing string, rateLimit bool) (rows []any, failed string, err error) {
	get := client.GithubDo
	if source.Public {
		get = client.GithubPublic
	}
	for number := 1; number <= githubPages; number++ {
		reply, err := get(c.ctx, source, path, gitsource.GithubRequest{Timeout: 20 * time.Second,
			Query: url.Values{"per_page": {strconv.Itoa(githubPageSize)}, "page": {strconv.Itoa(number)}}})
		if err != nil {
			return nil, "", err
		}
		if reply.Status >= 400 {
			return nil, githubFailure(client, reply, missing, rateLimit), nil
		}
		body, _ := apiwrite.Decode(reply.Body)
		if key != "" {
			object, _ := body.(fields)
			body = object.Get(key)
		}
		batch, _ := body.([]any)
		if rows = append(rows, batch...); len(batch) < githubPageSize {
			break
		}
	}
	return rows, "", nil
}

func githubFailure(client *gitsource.Client, reply *outbound.Response, missing string, rateLimit bool) string {
	if rateLimit {
		if text := client.GithubRateLimit(reply); text != "" {
			return text
		}
	}
	hint := "GitHub API request failed."
	switch reply.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		hint = "GitHub app credentials/installation invalid or missing permissions."
	case http.StatusNotFound:
		hint = missing
	}
	return hint + " (HTTP " + strconv.Itoa(reply.Status) + ")"
}

func pick(item any, keys ...string) fields {
	object, _ := item.(fields)
	out := m()
	for _, key := range keys {
		out.Set(key, object.Get(key))
	}
	return out
}

func listRepositories(c *call) (*response, error) {
	uuid, refused, err := c.uuidOf("github_app_uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	client, source, refused, err := c.githubApp(uuid)
	if refused != nil || err != nil {
		return refused, err
	}
	if source.Public || !hasInstallation(source) {
		return c.fail("This GitHub source is public or missing app installation credentials. list_github_repositories requires a configured GitHub App with installation access. "+
			"Use list_github_apps to pick a non-public app, or list_github_branches with owner/repo for public repositories.", "resource_uuid", uuid)
	}
	if denied, err := c.ensureTeamCredentials(); denied != nil || err != nil {
		return denied, err
	}
	rows, failed, err := c.githubPagesOf(client, source, "/installation/repositories", "repositories", "GitHub installation or endpoint not found.", false)
	if err != nil {
		failed = "Failed to load repositories: " + reason(err)
	}
	if failed != "" {
		return c.fail(failed, "resource_uuid", uuid)
	}
	repositories := []any{}
	for _, item := range rows {
		repositories = append(repositories, pick(item, "id", "name", "full_name", "private", "html_url", "default_branch"))
	}
	return c.success(c.respond(m("github_app_uuid", uuid, "repositories", repositories), nil, nil), "resource_uuid", uuid)
}

// reason is the message of an exception of PHP.
func reason(err error) string {
	var transport *url.Error
	if errors.As(err, &transport) {
		return "The connection to GitHub failed."
	}
	return err.Error()
}

var githubSegment = regexp.MustCompile(`^[A-Za-z0-9_.-]+\n?$`)

func listBranches(c *call) (*response, error) {
	uuid, refused, err := c.uuidOf("github_app_uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	owner, refused, err := c.uuidOf("owner")
	if refused != nil || err != nil {
		return refused, err
	}
	repository, refused, err := c.uuidOf("repo")
	if refused != nil || err != nil {
		return refused, err
	}
	if !githubSegment.MatchString(owner) {
		return c.fail("owner must be a valid GitHub login or organization name.")
	}
	if !githubSegment.MatchString(repository) {
		return c.fail("repo must be a valid GitHub repository name.")
	}
	client, source, refused, err := c.githubApp(uuid)
	if refused != nil || err != nil {
		return refused, err
	}
	if !source.Public {
		if denied, err := c.ensureTeamCredentials(); denied != nil || err != nil {
			return denied, err
		}
		// Without credentials GitHub could answer with a public repository of the same name.
		if !hasInstallation(source) {
			return c.fail("This GitHub app is not public and is missing installation credentials. Configure the app, or use a public GitHub source.", "resource_uuid", uuid)
		}
	}
	rows, failed, err := c.githubPagesOf(client, source, "/repos/"+owner+"/"+repository+"/branches", "", "Repository not found or not accessible to this GitHub app.", true)
	if err != nil {
		failed = "Failed to load branches: " + reason(err)
	}
	if failed != "" {
		return c.fail(failed, "resource_uuid", uuid)
	}
	branches := []any{}
	for _, item := range rows {
		branch := pick(item, "name", "protected")
		commit, _ := item.(fields).Get("commit").(fields)
		branch.Set("commit_sha", commit.Get("sha"))
		branches = append(branches, branch)
	}
	return c.success(c.respond(m("github_app_uuid", uuid, "owner", owner, "repo", repository, "branches", branches), nil, nil), "resource_uuid", uuid)
}
