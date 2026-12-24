package composestore

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// Entry is a service template as the "New resource" page and the logos use it. Data has every field of the file.
type Entry struct {
	Key  string
	Data *phpvalue.Map
}

// Catalog is get_service_templates() with every field, sorted by key.
func Catalog(u *apiwrite.Unit) ([]Entry, error) {
	source, raw, err := templateSource(u)
	if err != nil || source == "" {
		return nil, err
	}
	catalogCache.Lock()
	defer catalogCache.Unlock()
	if catalogCache.source == source {
		return catalogCache.all, nil
	}
	if raw, err = readTemplates(raw); err != nil {
		return nil, err
	}
	value, err := phpvalue.Decode(raw)
	if err != nil {
		return nil, err
	}
	entries, ok := value.(*phpvalue.Map)
	if !ok {
		return nil, errors.New("the service templates are not an object")
	}
	all := make([]Entry, 0, entries.Len())
	for _, key := range entries.Keys() {
		if data, ok := entries.Get(key).(*phpvalue.Map); ok {
			all = append(all, Entry{key, data})
		}
	}
	slices.SortStableFunc(all, func(a, b Entry) int { return phpvalue.Compare(a.Key, b.Key) })
	catalogCache.source, catalogCache.all = source, all
	return all, nil
}

// TypeOf is the template of a service: its type, or for an old service its name before the last dash.
func TypeOf(serviceType, name string) string {
	if !php.Blank(serviceType) {
		return serviceType
	}
	if at := strings.LastIndexByte(name, '-'); at >= 0 {
		return name[:at]
	}
	return name
}

// LastUpdated is get_service_templates_fetched_at(). ok is false without any templates.
func LastUpdated(u *apiwrite.Unit) (at time.Time, ok bool, err error) {
	source, _, err := templateSource(u)
	if err != nil {
		return at, false, err
	}
	at, err = time.Parse(time.RFC3339Nano, source[strings.LastIndexByte(source, ' ')+1:])
	return at, err == nil, nil
}

// TemplateFile is the time of the last change of the Compose file of a template. ok is false without a file.
func TemplateFile(key string) (at time.Time, ok bool) {
	for _, extension := range []string{"yaml", "yml"} {
		if file, err := os.Stat(filepath.Join(filepath.Dir(templatesFile()), "compose", key+"."+extension)); err == nil {
			return file.ModTime(), true
		}
	}
	return at, false
}
