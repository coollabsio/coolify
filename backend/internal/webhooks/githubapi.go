package webhooks

import (
	"context"
	"fmt"

	"app/internal/apiwrite"
	"app/internal/gitsource"
)

// The compare API returns at most 300 files and cannot paginate them.
const maxComparedFiles = 300

// CommitRangeFiles is getGithubCommitRangeFiles(). known is false after an API
// error or for a list that is not complete.
func CommitRangeFiles(ctx context.Context, client *gitsource.Client, app *gitsource.Github, name, before, after string) (files []string, known bool) {
	data, _, err := client.GithubAPI(ctx, app, repositoryPath(name)+"/compare/"+before+"..."+after, "GET", nil, true, 0)
	if err != nil {
		return nil, false
	}
	return changedNames(entries(get(data, "files")), maxComparedFiles)
}

// changedNames lists the names of the files. A renamed file also changes its previous path.
func changedNames(list []entry, limit int) (files []string, known bool) {
	if len(list) >= limit {
		return nil, false
	}
	files = []string{}
	for _, file := range list {
		for _, field := range []string{"filename", "previous_filename"} {
			if name := text(get(file.value, field)); name != "" {
				files = append(files, name)
			}
		}
	}
	return unique(files), true
}

// CommitMessage is getGithubCommitMessage(). It is nil after an error.
func CommitMessage(ctx context.Context, client *gitsource.Client, app *gitsource.Github, name, commit string) any {
	if commit == "HEAD" || apiwrite.Blank(commit) {
		return nil
	}
	data, _, err := client.GithubAPI(ctx, app, repositoryPath(name)+"/commits/"+commit, "GET", nil, false, 0)
	if err != nil {
		return nil
	}
	return get(data, "commit.message")
}

// GitHub returns at most 3000 files of a pull request.
const pullRequestPages, pullRequestPageSize = 30, 100

// PullRequestFiles is getGithubPullRequestFiles(). known is false after an API
// error or for a list that is not complete.
func PullRequestFiles(ctx context.Context, client *gitsource.Client, app *gitsource.Github, name string, pullRequest int64) (files []string, known bool) {
	for page := 1; page <= pullRequestPages; page++ {
		endpoint := fmt.Sprintf("%s/pulls/%d/files?per_page=%d&page=%d", repositoryPath(name), pullRequest, pullRequestPageSize, page)
		data, _, err := client.GithubAPI(ctx, app, endpoint, "GET", nil, true, 0)
		if err != nil {
			return nil, false
		}
		list := entries(data)
		for _, file := range list {
			if name := text(get(file.value, "filename")); name != "" && name != "0" {
				files = append(files, name)
			}
		}
		if len(list) < pullRequestPageSize {
			return files, true
		}
	}
	return nil, false
}
