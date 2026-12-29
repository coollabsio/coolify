package instanceupdate

import (
	"context"
	"errors"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
)

const (
	statusFile = "/data/coolify/source/.upgrade-status"
	statusLock = "/data/coolify/source/.upgrade-status.lock"
	// An upgrade without a new status for this long counts as stopped.
	runningFor = 15 * time.Minute
)

// host is the server that Coolify runs on, or nil.
func host(ctx context.Context, d *live.Deps) (*remote.Server, error) {
	server, err := remote.LoadServer(ctx, d.DB, 0)
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil, nil
	}
	return server, err
}

func readStatus(ctx context.Context, d *live.Deps, server *remote.Server) (string, error) {
	out, err := d.Remote.Run(ctx, server, []string{"cat " + statusFile + " 2>/dev/null || true"}, remote.Opts{IgnoreErrors: true})
	return out.Text, err
}

var timeLayouts = []string{time.RFC3339, "2006-01-02T15:04:05-0700", "2006-01-02 15:04:05", "2006-01-02T15:04:05"}

func parseTime(text string) (time.Time, bool) {
	for _, layout := range timeLayouts {
		if at, err := time.Parse(layout, strings.TrimSpace(text)); err == nil {
			return at, true
		}
	}
	return time.Time{}, false
}

func isRunning(status string, now time.Time) bool {
	parts := strings.Split(phpvalue.Trim(status), "|")
	if len(parts) < 3 || !slices.Contains([]string{"1", "2", "3", "4", "5"}, parts[0]) {
		return false
	}
	at, ok := parseTime(parts[2])
	return ok && now.Sub(at) <= runningFor
}

var startsLikeVersion = regexp.MustCompile(`^\d+\.\d+`)

func hasReached(running, target string) bool {
	if running == "" || target == "" {
		return false
	}
	return !startsLikeVersion.MatchString(target) || phpvalue.CompareVersions(running, target) >= 0
}

// Progress is LoadCoolifyUpgradeStatus::handle(): the status of the upgrade to a version for the upgrade dialog.
func Progress(ctx context.Context, d *live.Deps, target string) *apiwrite.Map {
	server, err := host(ctx, d)
	if err != nil || server == nil {
		return apiwrite.M("status", "none")
	}
	out, err := d.Remote.Run(ctx, server, []string{"cat " + statusFile + " 2>/dev/null || echo ''"}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return apiwrite.M("status", "none")
	}
	return progress(out.Text, d.Instance.Version, target, d.Now())
}

// progress is CoolifyUpgradeStatus::fromFile().
func progress(content, running, target string, now time.Time) *apiwrite.Map {
	reply := func(pairs ...any) *apiwrite.Map {
		return apiwrite.M(append(pairs, "running_version", running, "target_version", target)...)
	}
	parts := strings.Split(phpvalue.Trim(content), "|")
	if len(parts) < 3 {
		return reply("status", "none")
	}
	at, ok := parseTime(parts[2])
	if phpvalue.Trim(parts[2]) == "" {
		at, ok = now, true
	}
	if !ok || now.Sub(at) > 10*time.Minute {
		return reply("status", "none")
	}
	if parts[0] == "error" {
		return reply("status", "error", "step", 0, "message", parts[1])
	}
	step := apiwrite.Int(parts[0])
	switch {
	case step >= 6 && !hasReached(running, target):
		return reply("status", "in_progress", "step", step, "message", "Waiting for Coolify "+target+" to come online...")
	case step >= 6:
		return reply("status", "complete", "step", step, "message", parts[1])
	}
	return reply("status", "in_progress", "step", step, "message", parts[1])
}

var lineBreaks = regexp.MustCompile(`[|\r\n]+`)

// writeError is CoolifyUpgradeStatus::writeError(): the upgrade dialog shows the error. It keeps the status of an
// upgrade script that runs.
func writeError(ctx context.Context, d *live.Deps, message string) error {
	server, err := host(ctx, d)
	if err != nil || server == nil {
		return errors.Join(err, remote.ErrServerNotFound)
	}
	current, err := readStatus(ctx, d, server)
	if err != nil || isRunning(current, d.Now()) {
		return err
	}
	line := "error|" + phpvalue.Trim(lineBreaks.ReplaceAllString(message, " ")) + "|" + phptime.ISO(d.Now())
	script := `if command -v flock >/dev/null 2>&1; then exec 9>"$2"; flock -w 10 9 || exit 1; fi; ` +
		`if [ "$(cat "$1" 2>/dev/null)" = "$(printf %s "$3" | base64 -d)" ]; then printf %s "$4" | base64 -d > "$1"; echo >> "$1"; fi`
	encode := func(text string) string { return remote.Quote(phpvalue.Base64(text)) }
	command := "sh -c " + remote.Quote(script) + " _ " + remote.Quote(statusFile) + " " + remote.Quote(statusLock) + " " +
		encode(phpvalue.Trim(current)) + " " + encode(line)
	_, err = d.Remote.Run(ctx, server, []string{command}, remote.Opts{IgnoreErrors: true})
	return err
}

// clearError is CoolifyUpgradeStatus::clearError(): the dialog of a new attempt does not show the error of the last one.
func clearError(ctx context.Context, d *live.Deps) error {
	server, err := host(ctx, d)
	if err != nil || server == nil {
		return err
	}
	script := `if grep -q "^error|" "$1" 2>/dev/null; then rm -f "$1"; fi`
	_, err = d.Remote.Run(ctx, server, []string{"sh -c " + remote.Quote(script) + " _ " + remote.Quote(statusFile)}, remote.Opts{IgnoreErrors: true})
	return err
}

func logged(err error, what string) {
	if err != nil {
		log.Print("instanceupdate: " + what)
	}
}
