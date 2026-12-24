package composestore

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpserialize"
	"app/internal/remote"
)

// TemplatesURL is service_templates_cdn_url(). It is empty for a version without a release channel.
func TemplatesURL(version string) string { return templatesURL(version) }

// StoreTemplates is store_service_templates_bundle(). The web servers read the same bundle from the cache. It is false for an
// empty body or an error page, which does not replace the current templates.
func StoreTemplates(ctx context.Context, cache remote.RedisCache, root, version string, bundle []byte, now time.Time) (bool, error) {
	decoded, err := apiwrite.Decode(bundle)
	templates, ok := decoded.(*apiwrite.Map)
	if err != nil || !ok || isList(templates.Keys()) {
		return false, nil
	}
	// PHP also fills the cache when it cannot write the file.
	failed := os.WriteFile(filepath.Join(root, "templates", "service-templates-latest.json"), bundle, 0o644)
	value := phpserialize.List()
	value.Set("fetched_at", phpserialize.Text(now.UTC().Format("2006-01-02T15:04:05+00:00")))
	value.Set("json", phpserialize.Text(string(bundle)))
	if err := cache.PutValue(ctx, "coolify:service-templates-bundle:"+templatesURL(version), value, 0); err != nil {
		return false, err
	}
	return true, failed
}

// isList is array_is_list() of a decoded object. An empty one is a list.
func isList(keys []string) bool {
	for i, key := range keys {
		if key != strconv.Itoa(i) {
			return false
		}
	}
	return true
}
