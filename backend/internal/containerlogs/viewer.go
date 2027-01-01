package containerlogs

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/remote"
)

// The limits of the log viewer of the web pages (ReadContainerLogs).
const (
	MaxViewerLines = 50000
	MaxDisplay     = 5 * 1024 * 1024
	MaxDownload    = 50 * 1024 * 1024
)

var dockerTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?Z\n?$`)

// ViewerLines is the line count that the log viewer reads and shows: -1 is every line, and a missing count is 0.
func ViewerLines(lines int64) int64 {
	switch {
	case lines == -1:
		return -1
	case lines <= 0:
		return 1000
	}
	return min(lines, MaxViewerLines)
}

// RequestedLines is ViewerLines for the lines input of a request.
func RequestedLines(input any) int64 {
	lines, _ := apiwrite.FilterInt(input)
	return ViewerLines(lines)
}

// Tail is ReadContainerLogs::tail() for a line count.
func Tail(lines int64) string {
	if lines = ViewerLines(lines); lines == -1 {
		return "all"
	}
	return strconv.FormatInt(lines, 10)
}

// SinceFlags are the options of docker logs for the lines after a Docker timestamp. ok is false for another text.
func SinceFlags(since string) (flags string, ok bool) {
	if !dockerTime.MatchString(since) {
		return "", false
	}
	return "--since " + since + " -n " + strconv.Itoa(MaxViewerLines) + " -t", true
}

// View reads the logs of one container for the web pages. limit is the size where the output ends with a note.
// Docker writes stdout and stderr separately, so lines with a timestamp are sorted back into order.
func View(ctx context.Context, runner *remote.Runner, server *remote.Server, swarm bool, container, flags string, limit int, timestamps bool) (string, error) {
	command := "docker logs "
	if swarm {
		command = "docker service logs "
	}
	if flags = phpvalue.Trim(flags); flags != "" {
		flags += " "
	}
	return ViewCommand(ctx, runner, server, "timeout -k 5s 30s "+command+flags+container, limit, timestamps)
}

// ViewCommand is View for another command that prints logs.
func ViewCommand(ctx context.Context, runner *remote.Runner, server *remote.Server, command string, limit int, timestamps bool) (string, error) {
	if server.IsNonRoot() {
		command = remote.SudoLines([]string{command}, server.User)[0]
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	result, err := runner.Stream(ctx, server, "("+command+") 2>&1 | head -c "+strconv.Itoa(limit+1), remote.StreamOpts{})
	if err != nil {
		return "", err
	}
	text, cut := result.Stdout, len(result.Stdout) > limit
	if cut {
		text = text[:limit]
	}
	text = strings.TrimRight(remote.SanitizeUTF8(ansiColor.ReplaceAllString(text, "")), "\n")
	if timestamps {
		lines := strings.Split(text, "\n")
		slices.SortStableFunc(lines, func(a, b string) int {
			first, _, _ := strings.Cut(a, " ")
			second, _, _ := strings.Cut(b, " ")
			return phpvalue.Compare(first, second)
		})
		text = strings.Join(lines, "\n")
	}
	if cut {
		text += "\n\n[... Output truncated at " + strconv.Itoa(limit/1024/1024) + "MB limit ...]"
	}
	return text, nil
}
