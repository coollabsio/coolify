package nodebuild

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/gitclone"
)

const (
	maxFile   = 5 << 20
	fetchTime = 2 * time.Minute
)

// treeEntry is a line of git ls-tree: <mode> <type> <object> TAB <path>.
var treeEntry = regexp.MustCompile(`^(\d{6}) (\w+) ([0-9a-f]{40,64})\t`)

// File is a text file of a repository.
type File struct {
	Commit, Content string
	HostKeys        string // The SSH host keys to save with the source.
}

// ReadFile reads a file at the head of the branch, without the content of the other files. path is relative to the root, without a leading
// slash. It checks that the source belongs to the team and opens the repository. Call it without an open transaction.
func ReadFile(ctx context.Context, s *apiwrite.Service, team int64, source GitSource, path string) (*File, error) {
	login, err := credentialFor(ctx, s, team, source.Source, source.Repository)
	if err != nil {
		return nil, err
	}
	if login.hosts != nil {
		login.hosts.saved = gitclone.SavedHostKeys(source.HostKeys)
	}
	// The branch check gives the clear text for a branch that does not exist.
	commit, err := resolveCommit(ctx, s.HTTP, source.Repository, source.Branch, login)
	if err != nil {
		return nil, err
	}
	at, err := open(ctx, s.HTTP, source.Repository, login)
	if err != nil {
		return nil, err
	}
	defer at.close()
	for _, arguments := range [][]string{{"init", "--quiet"}, {"remote", "add", "origin", "--", source.Repository},
		{"fetch", "--quiet", "--depth", "1", "--filter=blob:none", "--no-tags", "origin", commit}} {
		if _, err := at.git(ctx, fetchTime, arguments...); err != nil {
			return nil, err
		}
	}
	entry, err := at.git(ctx, gitTime, "ls-tree", "--full-tree", commit, "--", path)
	if err != nil {
		return nil, err
	}
	found := treeEntry.FindStringSubmatch(entry)
	switch {
	case found == nil:
		return nil, refuse("The file /%s does not exist in the branch %s.", path, source.Branch)
	case found[1] == "120000":
		return nil, refuse("/%s is a symbolic link. Enter the location of the file itself.", path)
	case found[2] != "blob":
		return nil, refuse("/%s is not a file.", path)
	}
	size, err := at.git(ctx, fetchTime, "cat-file", "-s", found[3]) // It fetches the content of this file.
	if err != nil {
		return nil, err
	}
	if bytes, err := strconv.Atoi(strings.TrimSpace(size)); err != nil || bytes > maxFile {
		return nil, refuse("The file /%s is larger than 5 MiB.", path)
	}
	content, err := at.git(ctx, gitTime, "cat-file", "blob", found[3])
	if err != nil {
		return nil, err
	}
	if !utf8.ValidString(content) || strings.Contains(content, "\x00") {
		return nil, refuse("The file /%s is not a text file.", path)
	}
	file := &File{Commit: commit, Content: content, HostKeys: source.HostKeys}
	if login.hosts != nil {
		file.HostKeys = strings.Join(login.hosts.saved, "\n")
	}
	return file, nil
}
