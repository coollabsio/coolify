package sentinelreport

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/serverstate"
	"app/internal/websession"
)

var releaseStart = regexp.MustCompile(`^\d+\.\d+\.\d+`)

func forceInterval() time.Duration {
	if seconds, err := strconv.Atoi(os.Getenv("SENTINEL_PUSH_FORCE_INTERVAL_SECONDS")); err == nil {
		return time.Duration(seconds) * time.Second
	}
	return defaultForceInterval * time.Second
}

// LatestVersion is get_versions_data()['sentinel']['version']. It reads the cache of PHP but does not fill it,
// because the entry is a serialized PHP array.
func LatestVersion(ctx context.Context, env *serverstate.Env) (string, error) {
	if raw, err := env.Cache.Values.Get(ctx, env.Cache.Prefix+"coolify:versions").Result(); err == nil {
		if versions, err := websession.Parse(raw); err == nil {
			version, _ := versions.Get("sentinel").Get("version").Str()
			return version, nil
		}
	}
	latest, err := publishedVersion(ctx, env)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(env.Root, "upstream.json"))
	if err != nil {
		return "", err
	}
	upstream, err := apiwrite.Decode(raw)
	if err != nil {
		return "", err
	}
	pins, _ := upstream.(*apiwrite.Map)
	lines, _ := pins.Get("sentinel").(*apiwrite.Map)
	for _, line := range lines.Keys() {
		pin, _ := lines.Get(line).(*apiwrite.Map)
		pinned := apiwrite.String(pin.Get("version"))
		if !strings.HasPrefix(latest, strings.TrimPrefix(line, "v")+".") || phpvalue.CompareVersions(latest, pinned) < 0 {
			latest = pinned
		}
	}
	return latest, nil
}

// publishedVersion is the Sentinel version of the newest update channel in versions.json, which PHP reads from the
// CDN. It is empty before the first download.
func publishedVersion(ctx context.Context, env *serverstate.Env) (string, error) {
	raw, err := os.ReadFile(filepath.Join(env.Storage, "app", "versions.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	decoded, err := apiwrite.Decode(raw)
	if err != nil {
		return "", err
	}
	published, _ := decoded.(*apiwrite.Map)
	var follow, previous string
	if err := env.DB.QueryRowContext(ctx, "SELECT COALESCE(update_channel, ''), COALESCE(previous_update_channel, '') FROM instance_settings WHERE id = 0").Scan(&follow, &previous); err != nil {
		return "", err
	}
	coolify := func(channel string) string {
		versions, _ := published.Get(channel).(*apiwrite.Map)
		values, _ := versions.Get("coolify").(*apiwrite.Map)
		return apiwrite.String(values.Get("version"))
	}
	channels := []string{"stable", "preview", "nightly"}
	follows, until := max(0, slices.Index(channels, follow)), -1
	if previous != "" {
		until = max(0, slices.Index(channels, previous))
	}
	release := cmp.Or(releaseStart.FindString(env.Version), env.Version)
	newest := "stable"
	for rank, channel := range channels {
		version := coolify(channel)
		if version == "" || phpvalue.CompareVersions(version, coolify(newest)) <= 0 {
			continue
		}
		if rank <= follows || rank <= until && phpvalue.CompareVersions(version, release) < 0 {
			newest = channel
		}
	}
	versions, _ := published.Get(newest).(*apiwrite.Map)
	values, _ := versions.Get("sentinel").(*apiwrite.Map)
	return apiwrite.String(values.Get("version")), nil
}
