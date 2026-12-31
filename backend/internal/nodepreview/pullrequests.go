package nodepreview

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"app/internal/apiwrite"
	"app/internal/gitsource"
	"app/internal/phpvalue"
	"app/models"
)

// PullRequestInfo is one open pull request of a source.
type PullRequestInfo struct {
	Number   int64
	Title    string
	HTMLURL  string
	FromFork bool
}

// OpenPullRequestsResult is ClusterPreviews::openPullRequests().
type OpenPullRequestsResult struct {
	PullRequests       []PullRequestInfo
	RateLimitRemaining *string
}

// OpenPullRequests reads the open pull requests of the GitHub App, GitLab, or
// Gitea source of the application. It makes HTTP calls, so call it without an
// open transaction.
func OpenPullRequests(ctx context.Context, s *apiwrite.Service, workload *models.NodeWorkload) (*OpenPullRequestsResult, error) {
	cache, err := s.Cache()
	if err != nil {
		return nil, err
	}
	client := gitsource.ForJob(s, s.HTTP, cache)
	if workload.GitHubAppID != nil {
		source, err := client.Github(ctx, *workload.GitHubAppID)
		if err != nil {
			if gitsource.ErrNotFound(err) {
				return nil, refusal("Loading pull requests needs a GitHub App, GitLab, or Gitea source.")
			}
			return nil, err
		}
		body, reply, err := client.GithubAPI(ctx, source, "/repos/"+gitsource.Slug(text(workload.GitRepository))+"/pulls", http.MethodGet, nil, true, 0)
		if err != nil {
			return nil, err
		}
		list := []PullRequestInfo{}
		for _, item := range listOf(body) {
			pull, _ := item.(*apiwrite.Map)
			if pull == nil {
				continue
			}
			list = append(list, PullRequestInfo{
				Number:   apiwrite.Int(pull.Get("number")),
				Title:    apiwrite.String(pull.Get("title")),
				HTMLURL:  apiwrite.String(pull.Get("html_url")),
				FromFork: !sameJSON(pull.Child("head").Child("repo").Get("id"), pull.Child("base").Child("repo").Get("id")),
			})
		}
		result := &OpenPullRequestsResult{PullRequests: list}
		if values := reply.Header.Values("X-RateLimit-Remaining"); len(values) > 0 {
			value := values[0]
			result.RateLimitRemaining = &value
		}
		sortPullRequests(result.PullRequests)
		return result, nil
	}
	if workload.GitLabAppID != nil || workload.GiteaAppID != nil {
		gitlab := workload.GitLabAppID != nil
		var source *gitsource.OAuth
		if gitlab {
			source, err = client.Gitlab(ctx, *workload.GitLabAppID)
		} else {
			source, err = client.Gitea(ctx, *workload.GiteaAppID)
		}
		if err != nil {
			if gitsource.ErrNotFound(err) {
				return nil, refusal("Loading pull requests needs a GitHub App, GitLab, or Gitea source.")
			}
			return nil, err
		}
		repository := sourceRepositoryPath(source.HTMLURL, text(workload.GitRepository))
		if repository == "" {
			return nil, refusal("The repository is not under the URL of its source.")
		}
		result := &OpenPullRequestsResult{PullRequests: []PullRequestInfo{}}
		if gitlab {
			encoded := phpvalue.RawURLEncode(repository)
			data, err := client.OAuthAPI(ctx, source, "/projects/"+encoded+"/merge_requests?state=opened&per_page=100", http.MethodGet, nil)
			if err != nil {
				return nil, err
			}
			for _, item := range listOf(data) {
				merge, _ := item.(*apiwrite.Map)
				if merge == nil {
					continue
				}
				result.PullRequests = append(result.PullRequests, PullRequestInfo{
					Number:   apiwrite.Int(merge.Get("iid")),
					Title:    apiwrite.String(merge.Get("title")),
					HTMLURL:  apiwrite.String(merge.Get("web_url")),
					FromFork: !sameJSON(merge.Get("source_project_id"), merge.Get("target_project_id")),
				})
			}
		} else {
			parts := strings.SplitN(repository, "/", 2)
			path := phpvalue.RawURLEncode(parts[0])
			if len(parts) == 2 {
				path += "/" + phpvalue.RawURLEncode(parts[1])
			}
			data, err := client.OAuthAPI(ctx, source, "/repos/"+path+"/pulls?state=open&limit=50", http.MethodGet, nil)
			if err != nil {
				return nil, err
			}
			for _, item := range listOf(data) {
				pull, _ := item.(*apiwrite.Map)
				if pull == nil {
					continue
				}
				result.PullRequests = append(result.PullRequests, PullRequestInfo{
					Number:   apiwrite.Int(pull.Get("number")),
					Title:    apiwrite.String(pull.Get("title")),
					HTMLURL:  apiwrite.String(pull.Get("html_url")),
					FromFork: !sameJSON(pull.Child("head").Child("repo").Get("id"), pull.Child("base").Child("repo").Get("id")),
				})
			}
		}
		sortPullRequests(result.PullRequests)
		return result, nil
	}
	return nil, refusal("Loading pull requests needs a GitHub App, GitLab, or Gitea source.")
}

func sortPullRequests(list []PullRequestInfo) {
	sort.SliceStable(list, func(i, j int) bool { return list[i].Number < list[j].Number })
}

func listOf(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case *apiwrite.Map:
		out := make([]any, 0, v.Len())
		for _, key := range v.Keys() {
			out = append(out, v.Get(key))
		}
		return out
	}
	return nil
}

func sameJSON(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	switch left := a.(type) {
	case int64:
		right, ok := b.(int64)
		return ok && left == right
	case float64:
		right, ok := b.(float64)
		return ok && left == right
	case string:
		right, ok := b.(string)
		return ok && left == right
	case bool:
		right, ok := b.(bool)
		return ok && left == right
	}
	return false
}

// sourceRepositoryPath is CreateClusterGitWorkload::sourceRepositoryPath().
func sourceRepositoryPath(sourceURL, repository string) string {
	target, ok := phpvalue.ParseURL(repository)
	if !ok {
		return ""
	}
	source, ok := phpvalue.ParseURL(sourceURL)
	if !ok {
		return ""
	}
	origin := func(parts phpvalue.URL) string {
		value := strings.ToLower(parts.Host)
		if parts.HasPort {
			value += ":" + numberText(int64(parts.Port))
		}
		return value
	}
	if origin(target) != origin(source) {
		return ""
	}
	sourcePath := strings.Trim(source.Path, "/")
	path := strings.Trim(target.Path, "/")
	if sourcePath != "" {
		if !strings.HasPrefix(strings.ToLower(path)+"/", strings.ToLower(sourcePath)+"/") {
			return ""
		}
		path = path[len(sourcePath)+1:]
	}
	if len(path) >= 4 && strings.EqualFold(path[len(path)-4:], ".git") {
		path = path[:len(path)-4]
	}
	if path == "" {
		return ""
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return ""
		}
	}
	return path
}
