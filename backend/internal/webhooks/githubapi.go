package webhooks

import (
	"context"

	"app/internal/gitsource"
)

// The compare API returns at most 300 files and cannot paginate them.
const maxComparedFiles = 300

// CommitRangeFiles is getGithubCommitRangeFiles(). known is false after an API
// error or for a list that is not complete.
func CommitRangeFiles(ctx context.Context, client *gitsource.Client, source int64, name, before, after string) (files []string, known bool) {
	app, err := client.Github(ctx, source)
	if err != nil {
		return nil, false
	}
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
