package composestore

import (
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// Entry is a service template as the "New resource" page and the logos use it. Data has every field of the file.
type Entry struct {
	Key  string
	Data *phpvalue.Map
}

// Catalog is get_service_templates() with every field, in the order of the file.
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
