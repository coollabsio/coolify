// Package instanceupdate finds new versions of Coolify and starts the automatic update. It ports
// bootstrap/helpers/versions.php, App\Services\AutoUpdateNotifier and App\Actions\Server\UpdateCoolify.
package instanceupdate

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/outbound"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/remote"
)

const cacheKey = "coolify:versions"

// Versions are the versions of the channel that the instance follows.
type Versions struct {
	Coolify string
	Helper  string
	Script  string // The URL of the upgrade script. Empty before the first download of versions.json.
}

func env(name, fallback string) string {
	if value, found := os.LookupEnv(name); found {
		return value
	}
	return fallback
}

func versionsURL() string {
	return env("VERSIONS_URL", env("CDN_URL", "https://cdn.coollabs.io")+"/coolify/versions.json")
}

func defaultScriptURL() string {
	return env("UPGRADE_SCRIPT_URL", env("CDN_URL", "https://cdn.coollabs.io")+"/coolify/upgrade.sh")
}

func scriptURL(channel string) string {
	if channel == "stable" {
		return defaultScriptURL()
	}
	url := versionsURL()
	return url[:strings.LastIndex(url, "/")] + "/" + channel + "/upgrade.sh"
}

func versionsPath() string {
	return filepath.Join(remote.ConfigFromEnv().StorageDir, "app", "versions.json")
}

// Load is get_versions_data(). It reads the cache of PHP but does not fill it, because the entry is a serialized PHP array.
func Load(ctx context.Context, d *live.Deps) (Versions, error) {
	if raw, err := d.Redis.Get(ctx, d.CachePrefix+cacheKey).Result(); err == nil {
		if cached, err := phpserialize.Parse(raw); err == nil {
			var v Versions
			v.Coolify, _ = cached.Get("coolify").Get("version").Str()
			v.Helper, _ = cached.Get("helper").Get("version").Str()
			v.Script, _ = cached.Get("upgrade_script_url").Str()
			return v, nil
		}
	}
	v := Versions{Coolify: d.Instance.Version}
	channels, err := storedChannels()
	if err != nil {
		return v, err
	}
	if channels != nil {
		settings, err := notify.InstanceSettings(ctx, d)
		if err != nil {
			return v, err
		}
		channel := newestChannel(channels, settings, d.Instance.Version)
		v = Versions{Coolify: version(channels, channel, "coolify"), Helper: version(channels, channel, "helper"), Script: scriptURL(channel)}
		if phpvalue.CompareVersions(d.Instance.Version, v.Coolify) > 0 {
			v.Coolify = d.Instance.Version
		}
	}
	pins, err := pinnedHelpers(d)
	if err != nil {
		return v, err
	}
	for _, line := range pins.Keys() {
		pin, _ := pins.Get(line).(*apiwrite.Map)
		pinned := apiwrite.String(pin.Get("version"))
		if !strings.HasPrefix(v.Helper, line[1:]+".") || phpvalue.CompareVersions(v.Helper, pinned) < 0 {
			v.Helper = pinned
		}
	}
	return v, nil
}

func decode(raw []byte) (*apiwrite.Map, error) {
	value, err := apiwrite.Decode(raw)
	if err != nil {
		return nil, err
	}
	m, ok := value.(*apiwrite.Map)
	if !ok {
		return nil, errors.New("instanceupdate: a JSON object is missing")
	}
	return m, nil
}

// storedChannels is the copy of versions.json on this node, or nil before the first download.
func storedChannels() (*apiwrite.Map, error) {
	raw, err := os.ReadFile(versionsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decode(raw)
}

func pinnedHelpers(d *live.Deps) (*apiwrite.Map, error) {
	raw, err := os.ReadFile(filepath.Join(d.Instance.Root, "upstream.json"))
	if err != nil {
		return nil, err
	}
	pins, err := decode(raw)
	if err != nil {
		return nil, err
	}
	helpers, _ := pins.Get("helper").(*apiwrite.Map)
	return helpers, nil
}

func version(channels *apiwrite.Map, channel, product string) string {
	versions, _ := channels.Get(channel).(*apiwrite.Map)
	values, _ := versions.Get(product).(*apiwrite.Map)
	return apiwrite.String(values.Get("version"))
}

var releaseStart = regexp.MustCompile(`^\d+\.\d+\.\d+`)

// newestChannel is newest_update_channel().
func newestChannel(versions *apiwrite.Map, settings *apiwrite.Record, running string) string {
	channels := []string{"stable", "preview", "nightly"}
	follows, until := max(0, slices.Index(channels, settings.Text("update_channel"))), -1
	if previous := settings.Text("previous_update_channel"); previous != "" {
		until = max(0, slices.Index(channels, previous))
	}
	release := cmp.Or(releaseStart.FindString(running), running)
	newest := "stable"
	for rank, channel := range channels {
		v := version(versions, channel, "coolify")
		if v == "" || phpvalue.CompareVersions(v, version(versions, newest, "coolify")) <= 0 {
			continue
		}
		if rank <= follows || rank <= until && phpvalue.CompareVersions(v, release) < 0 {
			newest = channel
		}
	}
	return newest
}

// fetch is fetch_latest_versions(). The channels are nil when the CDN has no usable answer.
func fetch(ctx context.Context, d *live.Deps, tries int) (channels *apiwrite.Map, latest Versions, err error) {
	response, err := d.HTTP.Do(ctx, outbound.Request{
		Method: http.MethodGet, URL: versionsURL(), Timeout: 10 * time.Second, ConnectTimeout: 10 * time.Second,
		Retry: outbound.Retry{Times: tries, Delay: retryDelay, When: func(err error) bool {
			failed := &outbound.StatusError{}
			return !errors.As(err, &failed) || failed.Response.Status == http.StatusTooManyRequests || failed.Response.Status >= 500
		}},
	})
	if err != nil {
		return nil, latest, err
	}
	if channels, err = decode(response.Body); err != nil || response.Status >= 400 {
		return nil, latest, nil
	}
	settings, err := notify.InstanceSettings(ctx, d)
	if err != nil {
		return nil, latest, err
	}
	channel := newestChannel(channels, settings, d.Instance.Version)
	if !channels.Has(channel) {
		return nil, latest, errors.New(`Undefined array key "` + channel + `"`)
	}
	return channels, Versions{Coolify: version(channels, channel, "coolify"), Script: scriptURL(channel)}, nil
}

// retryDelay is cdn_retry_delay_ms().
func retryDelay(attempt int, err error) time.Duration {
	seconds := 1 << attempt
	if failed := (&outbound.StatusError{}); errors.As(err, &failed) {
		if after, err := strconv.Atoi(strings.TrimSpace(failed.Response.Header.Get("Retry-After"))); err == nil && after > 0 {
			seconds = min(after, 60)
		}
	}
	return time.Duration(seconds+rand.IntN(seconds+1)) * time.Second
}

// refresh is refresh_versions_file(). ok is false when the CDN has no usable answer.
func refresh(ctx context.Context, d *live.Deps, tries int) (v Versions, ok bool, err error) {
	channels, latest, err := fetch(ctx, d, tries)
	if err != nil {
		return v, false, err
	}
	if channels == nil {
		log.Print("instanceupdate: the CDN has no versions.json, so the local file stays")
		return v, false, nil
	}
	settings, err := notify.InstanceSettings(ctx, d)
	if err != nil {
		return v, false, err
	}
	stored, err := storedChannels()
	if err != nil {
		return v, false, err
	}
	if stored != nil {
		if existing := version(stored, newestChannel(stored, settings, d.Instance.Version), "coolify"); existing != "" && phpvalue.CompareVersions(existing, latest.Coolify) > 0 {
			log.Print("instanceupdate: the CDN has an older Coolify version than the local file")
			v, err = Load(ctx, d)
			return v, err == nil, err
		}
	}
	raw, err := apiwrite.Encode(channels)
	if err != nil {
		return v, false, err
	}
	if err := replaceFile(versionsPath(), indent(raw)); err != nil {
		return v, false, err
	}
	if err := d.Redis.Del(ctx, d.CachePrefix+cacheKey).Err(); err != nil {
		return v, false, err
	}
	if v, err = Load(ctx, d); err != nil {
		return v, false, err
	}
	return v, true, UpdateHelper(ctx, d, v)
}

// indent is JSON_PRETTY_PRINT.
func indent(raw []byte) []byte {
	var out bytes.Buffer
	_ = json.Indent(&out, raw, "", "    ")
	return out.Bytes()
}

// replaceFile is File::replace(): readers see the old or the new file.
func replaceFile(file string, content []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(file), path.Base(file))
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	_, err = temporary.Write(content)
	if err := errors.Join(err, temporary.Chmod(0o644), temporary.Close()); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), file)
}

// UpdateHelper is update_helper_version(): it stores the version of the helper image when it is newer.
func UpdateHelper(ctx context.Context, d *live.Deps, v Versions) error {
	if v.Helper == "" || v.Helper == "0" {
		return nil
	}
	return change(ctx, d, func(settings *apiwrite.Record) *apiwrite.Map {
		if phpvalue.CompareVersions(v.Helper, settings.Text("helper_version")) <= 0 {
			return nil
		}
		return apiwrite.M("helper_version", v.Helper)
	})
}

// change updates the instance settings with the values that pick returns.
func change(ctx context.Context, d *live.Deps, pick func(settings *apiwrite.Record) *apiwrite.Map) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := u.Load("instance_settings", "id=$1", 0)
		if err != nil {
			return err
		}
		if settings == nil {
			return live.ErrMissingModel
		}
		values := pick(settings)
		if values == nil {
			return nil
		}
		if err := settings.Fill(values); err != nil {
			return err
		}
		return u.Save(settings)
	})
}

// helperVersion is getHelperVersion().
func helperVersion(d *live.Deps, settings *apiwrite.Record) (string, error) {
	pins, err := pinnedHelpers(d)
	if err != nil || pins.Len() == 0 {
		return "", errors.Join(err, errors.New("instanceupdate: upstream.json has no helper version"))
	}
	pin, _ := pins.Get(pins.Keys()[0]).(*apiwrite.Map)
	pinned := apiwrite.String(pin.Get("version"))
	fetched := settings.Text("helper_version")
	if fetched != "" && fetched != "0" && phpvalue.CompareVersions(fetched, pinned) > 0 {
		return fetched, nil
	}
	return pinned, nil
}
