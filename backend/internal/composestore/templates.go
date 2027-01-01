package composestore

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/config"
	"github.com/redis/go-redis/v9"
)

// Template is one entry of the one-click service templates.
type Template struct {
	Key     string
	Compose string
	Envs    []string // "KEY=value" lines
	Port    int
}

// templateCache holds the parsed templates of the newest source, because the file has 1.5 MB.
var templateCache struct {
	sync.Mutex
	source string
	all    map[string]*Template
}

var catalogCache struct {
	sync.Mutex
	source string
	all    []Entry
}

var bundleCache struct {
	sync.Mutex
	version, source string
	raw             []byte
}

var (
	stableRelease  = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	previewRelease = regexp.MustCompile(`^\d+\.\d+\.\d+-(beta|rc)\.\d+$`)
	nightlyRelease = regexp.MustCompile(`^\d+\.\d+\.\d+-(alpha\.\d+|(alpha|beta|rc)\.\d+\.\d{8}\.\d+)$`)
	arrayHeader    = regexp.MustCompile(`^a:\d+:\{`)
)

// FindTemplate gives the template of a service type, or nil. A type that was
// renamed finds the new template.
func FindTemplate(u *apiwrite.Unit, name string) (*Template, error) {
	if php.Blank(name) {
		return nil, nil
	}
	all, err := Templates(u)
	if err != nil {
		return nil, err
	}
	if found := all[name]; found != nil {
		return found, nil
	}
	if name == "denoKV" {
		return all["deno-kv"], nil
	}
	return nil, nil
}

// Templates is get_service_templates(): the bundle that Horizon downloaded, or
// else the file of the release.
func Templates(u *apiwrite.Unit) (map[string]*Template, error) {
	source, raw, err := templateSource(u)
	if err != nil || source == "" {
		return nil, err
	}
	templateCache.Lock()
	defer templateCache.Unlock()
	if templateCache.source == source {
		return templateCache.all, nil
	}
	if raw, err = readTemplates(raw); err != nil {
		return nil, err
	}
	all, err := parseTemplates(raw)
	if err != nil {
		return nil, err
	}
	templateCache.source, templateCache.all = source, all
	return all, nil
}

func templatesFile() string {
	return filepath.Join(config.Get().Paths.Root, "templates", "service-templates-latest.json")
}

// templateSource names the version of the templates, "" without any. raw is nil
// when the file of the release has them.
func templateSource(u *apiwrite.Unit) (source string, raw []byte, err error) {
	version, err := release()
	if err != nil {
		return "", nil, err
	}
	if u.Effects != nil && u.Effects.Redis != nil {
		source, raw, err := cachedBundle(u.Ctx, u.Effects.Redis, u.Effects.Prefix+"coolify:service-templates-bundle:"+templatesURL(version))
		if err != nil || source != "" {
			return source, raw, err
		}
	}
	file, err := os.Stat(templatesFile())
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	return templatesFile() + " " + file.ModTime().Format(time.RFC3339Nano), nil, nil
}

// bundleHead covers the time of the bundle and the length of its JSON, which PHP and Go write first.
const bundleHead = 256

// cachedBundle reads the complete bundle only when its size or its head changed. A bundle without its time in the head is
// always read.
func cachedBundle(ctx context.Context, client redis.UniversalClient, key string) (source string, raw []byte, err error) {
	pipe := client.Pipeline()
	size, head := pipe.StrLen(ctx, key), pipe.GetRange(ctx, key, 0, bundleHead-1)
	if _, err := pipe.Exec(ctx); err != nil {
		return "", nil, err
	}
	version := func(size int64, head string) string { return key + " " + strconv.FormatInt(size, 10) + " " + head }
	bundleCache.Lock()
	defer bundleCache.Unlock()
	if bundleCache.source != "" && bundleCache.version == version(size.Val(), head.Val()) {
		return bundleCache.source, bundleCache.raw, nil
	}
	bundle, err := client.Get(ctx, key).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return "", nil, err
	}
	fields := serializedStrings(bundle)
	if fields["json"] == "" {
		return "", nil, nil
	}
	source, raw = "bundle "+strconv.Itoa(len(bundle))+" "+fields["fetched_at"], []byte(fields["json"])
	start := bundle[:min(len(bundle), bundleHead)]
	if fields["fetched_at"] != "" && strings.Contains(start, `"`+fields["fetched_at"]+`";`) {
		bundleCache.version, bundleCache.source, bundleCache.raw = version(int64(len(bundle)), start), source, raw
	}
	return source, raw, nil
}

func readTemplates(raw []byte) ([]byte, error) {
	if raw != nil {
		return raw, nil
	}
	return os.ReadFile(templatesFile())
}

func parseTemplates(raw []byte) (map[string]*Template, error) {
	var entries map[string]struct {
		Compose string
		Envs    *string
		Port    json.RawMessage
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	all := map[string]*Template{}
	for key, entry := range entries {
		text, err := base64.StdEncoding.DecodeString(entry.Compose)
		if err != nil {
			return nil, errors.New("the template " + key + " is not valid base64")
		}
		t := &Template{Key: key, Compose: string(text), Port: php.Int(strings.Trim(string(bytes.TrimSpace(entry.Port)), `"`))}
		if entry.Envs != nil && *entry.Envs != "" {
			envs, err := base64.StdEncoding.DecodeString(*entry.Envs)
			if err != nil {
				return nil, errors.New("the variables of the template " + key + " are not valid base64")
			}
			t.Envs = slices.DeleteFunc(strings.FieldsFunc(string(envs), func(c rune) bool { return c == '\n' || c == '\r' }),
				func(line string) bool { return line == "0" }) // empty() of PHP
		}
		all[key] = t
	}
	return all, nil
}

// templatesURL is service_templates_cdn_url(), the last part of the cache key.
func templatesURL(version string) string {
	const base, file = "https://cdn.coollabs.io/coolify/", "service-templates-latest.json"
	switch {
	case config.Get().Local():
		return ""
	case stableRelease.MatchString(version):
		return base + file
	case previewRelease.MatchString(version):
		return base + "preview/" + file
	case nightlyRelease.MatchString(version):
		return base + "nightly/" + file
	}
	return ""
}

// serializedStrings reads a serialized PHP array that has only strings.
func serializedStrings(text string) map[string]string {
	header := arrayHeader.FindString(text)
	if header == "" {
		return nil
	}
	text = text[len(header):]
	next := func() (string, bool) {
		size, rest, ok := strings.Cut(strings.TrimPrefix(text, "s:"), ":")
		length, err := strconv.Atoi(size)
		if !ok || !strings.HasPrefix(text, "s:") || err != nil || length < 0 || len(rest) < length+3 || rest[0] != '"' || rest[length+1:length+3] != `";` {
			return "", false
		}
		text = rest[length+3:]
		return rest[1 : length+1], true
	}
	out := map[string]string{}
	for text != "}" {
		key, ok := next()
		if !ok {
			return nil
		}
		if out[key], ok = next(); !ok {
			return nil
		}
	}
	return out
}
