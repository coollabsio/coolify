package projectconfig

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
)

var kindTags = map[string]string{"create": "New", "update": "Changed", "remove": "Removed", "rename": "Renamed", "import": "Adopted", "unmanage": "No longer managed"}

// recordGroups have records as entries: a missing value means added or removed, not the default.
var recordGroups = []string{"env", "storages", "files", "scheduled_tasks", "backups", "storage_backups", "services"}

func tagOf(kind, other string) string {
	if tag := kindTags[kind]; tag != "" {
		return tag
	}
	return other
}

// Groups is ConfigPlanView::groups(): one row for each resource of the changes of a plan.
func Groups(changes []any) []any {
	out, byKey := []any{}, map[string]*apiwrite.Map{}
	for _, item := range changes {
		change := object(item)
		if change == nil {
			change = apiwrite.M()
		}
		key, kind := apiwrite.String(change.Get("key")), "update"
		if change.Get("kind") != nil {
			kind = apiwrite.String(change.Get("kind"))
		}
		group := byKey[key]
		if group == nil {
			group = apiwrite.M("key", key, "kind", kind, "tag", tagOf(kind, "Changed"), "destructive", false, "removes", false, "detail", nil, "fields", []any{})
			byKey[key], out = group, append(out, group)
		}
		current, fields := group.Get("kind").(string), group.Get("fields").([]any)
		path, destructive := apiwrite.String(change.Get("path")), apiwrite.Bool(change.Get("destructive"))
		replaces := func(kind string) bool { return kind == "create" || kind == "remove" }
		switch {
		case kind == "update" && path != "":
			value := "changed"
			if !apiwrite.Bool(change.Get("secret")) {
				value = describe(path, change.Get("from"), change.Get("to"))
			}
			group.Set("fields", append(fields, apiwrite.M("path", path, "value", value, "destructive", destructive)))
		case current != kind && replaces(kind) && replaces(current):
			group.Set("kind", "replace")
			group.Set("tag", "Replaced")
		case len(fields) == 0 || kind != "update":
			if current == "update" {
				current = kind
			}
			group.Set("kind", current)
			group.Set("tag", tagOf(current, group.Get("tag").(string)))
		}
		if kind == "rename" {
			group.Set("detail", "from "+apiwrite.String(change.Get("from")))
		}
		if kind == "remove" {
			group.Set("removes", true)
		}
		if destructive {
			group.Set("destructive", true)
		}
	}
	return out
}

func describe(path string, from, to any) string {
	before, after := "default", "default"
	if group, _, _ := strings.Cut(path, "."); slices.Contains(recordGroups, group) {
		before, after = "none", "removed"
	}
	return shown(from, before) + " → " + shown(to, after)
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func shown(value any, empty string) string {
	// item is an entry of a list or an object. PHP shows a boolean of a list as "1" or "".
	item := func(value any, named bool) string {
		switch v := value.(type) {
		case bool:
			if named {
				return onOff(v)
			}
		case nil, []any, *apiwrite.Map:
			raw, _ := apiwrite.Encode(v)
			return string(raw)
		}
		return apiwrite.String(value)
	}
	parts := []string{}
	switch v := value.(type) {
	case nil:
		return empty
	case bool:
		return onOff(v)
	case []any:
		for _, entry := range v {
			parts = append(parts, item(entry, false))
		}
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			parts = append(parts, key+": "+item(v.Get(key), true))
		}
	default:
		if value == "" {
			return empty
		}
		return apiwrite.String(value)
	}
	if len(parts) == 0 {
		return empty
	}
	return strings.Join(parts, ", ")
}
