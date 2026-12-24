package logdrain

import (
	"slices"

	"app/internal/apiwrite"
)

// ConvertLegacy is LegacyLogDrainFields::convert(): it replaces the flat fields of settings from an older instance with
// logdrain_type and logdrain_config. Settings without flat fields stay as they are.
func ConvertLegacy(settings *apiwrite.Map) *apiwrite.Map {
	legacy := []string{"is_logdrain_highlight_enabled", "logdrain_highlight_project_id"}
	for _, flag := range Flags {
		legacy = append(legacy, flag.Name)
	}
	for _, field := range Fields {
		legacy = append(legacy, field.Name)
	}
	if !slices.ContainsFunc(settings.Keys(), func(key string) bool { return slices.Contains(legacy, key) }) {
		return settings
	}
	out := apiwrite.M()
	for _, key := range settings.Keys() {
		if !slices.Contains(legacy, key) {
			out.Set(key, settings.Get(key))
		}
	}
	if out.Get("logdrain_type") == nil {
		out.Set("logdrain_type", nil)
		for _, flag := range Flags {
			if (apiwrite.Input{Map: settings}).Boolean(flag.Name, false) {
				out.Set("logdrain_type", string(flag.Type))
				break
			}
		}
	}
	if out.Get("logdrain_config") == nil {
		config := apiwrite.M()
		for _, field := range Fields {
			if value := settings.Get(field.Name); !apiwrite.Blank(value) {
				config.SetPath(string(field.Type)+"."+field.Key, value)
			}
		}
		out.Set("logdrain_config", nil)
		if config.Len() > 0 {
			out.Set("logdrain_config", config)
		}
	}
	return out
}
