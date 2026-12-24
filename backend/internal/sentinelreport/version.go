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
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/serverstate"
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
		if versions, err := phpserialize.Parse(raw); err == nil {
			version, _ := versions.Get("sentinel").Get("version").Str()
			return version, nil
		}
	}
	published, err := publishedVersions(ctx, env)
	if err != nil {
		return "", err
	}
	values, _ := published.Get("sentinel").(*apiwrite.Map)
	latest := apiwrite.String(values.Get("version"))
	lines, err := pinnedLines(env, "sentinel")
	if err != nil {
		return "", err
	}
	for _, line := range lines.Keys() {
		pin, _ := lines.Get(line).(*apiwrite.Map)
		pinned := apiwrite.String(pin.Get("version"))
		if !strings.HasPrefix(latest, strings.TrimPrefix(line, "v")+".") || phpvalue.CompareVersions(latest, pinned) < 0 {
			latest = pinned
		}
	}
	return latest, nil
}

// TraefikVersions is get_traefik_versions(): the latest version of each release line, by "v3.8".
func TraefikVersions(ctx context.Context, env *serverstate.Env) (*apiwrite.Map, error) {
	latest := apiwrite.M()
	if raw, err := env.Cache.Values.Get(ctx, env.Cache.Prefix+"coolify:versions").Result(); err == nil {
		if versions, err := phpserialize.Parse(raw); err == nil {
			for _, item := range versions.Get("traefik").Items() {
				version, _ := item.Value.Str()
				latest.Set(item.Key.String(), version)
			}
			return latest, nil
		}
	}
	published, err := publishedVersions(ctx, env)
	if err != nil {
		return nil, err
	}
	if values, _ := published.Get("traefik").(*apiwrite.Map); values != nil {
		latest = values
	}
	lines, err := pinnedLines(env, "traefik")
	if err != nil {
		return nil, err
	}
	for _, line := range lines.Keys() {
		pin, _ := lines.Get(line).(*apiwrite.Map)
		pinned, current := apiwrite.String(pin.Get("version")), apiwrite.String(latest.Get(line))
		if !strings.HasPrefix(current, strings.TrimPrefix(line, "v")+".") || phpvalue.CompareVersions(current, pinned) < 0 {
			latest.Set(line, pinned)
		}
	}
	return latest, nil
}

// pinnedLines are the minimum versions of upstream.json by release line.
func pinnedLines(env *serverstate.Env, name string) (*apiwrite.Map, error) {
	raw, err := os.ReadFile(filepath.Join(env.Root, "upstream.json"))
	if err != nil {
		return nil, err
	}
	upstream, err := apiwrite.Decode(raw)
	pins, _ := upstream.(*apiwrite.Map)
	lines, _ := pins.Get(name).(*apiwrite.Map)
	return lines, err
}

// publishedVersions are the versions of the newest update channel in versions.json, which PHP reads from the
// CDN. It is nil before the first download.
func publishedVersions(ctx context.Context, env *serverstate.Env) (*apiwrite.Map, error) {
	raw, err := os.ReadFile(filepath.Join(env.Storage, "app", "versions.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	decoded, err := apiwrite.Decode(raw)
	if err != nil {
		return nil, err
	}
	published, _ := decoded.(*apiwrite.Map)
	var follow, previous string
	if err := env.DB.QueryRowContext(ctx, "SELECT COALESCE(update_channel, ''), COALESCE(previous_update_channel, '') FROM instance_settings WHERE id = 0").Scan(&follow, &previous); err != nil {
		return nil, err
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
	return versions, nil
}
