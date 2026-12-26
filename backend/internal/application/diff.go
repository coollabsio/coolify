package application

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// Change is the ConfigurationDiff between the last successful deployment and the application now.
type Change struct {
	unknown bool
	changes []any
}

// Unknown is isLegacyFallback(): the last deployment stored no snapshot.
func (c Change) Unknown() bool { return c.unknown }

// RequiresBuild is requiresBuild().
func (c Change) RequiresBuild() bool { return c.unknown || len(c.buildReasons()) > 0 }

// buildInput matches the settings that go to the builder, although they need no build for PHP: Nixpacks and Railpack read
// their variables also when these are not build-time variables. The server that builds also tags the image and pushes it.
var buildInput = regexp.MustCompile(`^(runtime\.(start_command|docker_registry_image_(name|tag))|(environment\.|shared_variables\.shared:)(NIXPACKS|RAILPACK).+)$`)

// reachesBuild tells whether a change can have an effect on the server that builds. It covers more than RequiresBuild.
func (c Change) reachesBuild() bool {
	return slices.ContainsFunc(c.changes, func(value any) bool {
		change := value.(*apiwrite.Map)
		key := apiwrite.String(change.Get("key"))
		if slices.Contains(startVariables, strings.TrimPrefix(key, "environment.")) {
			return false
		}
		return change.Get("impact") == forBuild || buildInput.MatchString(key)
	})
}

func (c Change) buildReasons() []any {
	if c.unknown {
		return []any{"The last deployment stored no configuration snapshot"}
	}
	reasons := []any{}
	for _, value := range c.changes {
		change := value.(*apiwrite.Map)
		if change.Get("impact") != forBuild {
			continue
		}
		reason := apiwrite.String(change.Get("label"))
		if change.Get("section") == "environment" {
			reason += " (build-time variable)"
		}
		reasons = append(reasons, reason)
	}
	return reasons
}

func (c Change) toArray() *apiwrite.Map {
	changes := c.changes
	if changes == nil {
		changes = []any{}
	}
	changed := len(changes) > 0
	return apiwrite.M("changed", changed, "count", int64(len(changes)), "requires_build", c.RequiresBuild(), "build_reasons", c.buildReasons(),
		"requires_redeploy", changed, "legacy_fallback", c.unknown, "changes", changes)
}

type snapshotEntry struct {
	*apiwrite.Map
	section string
	label   any
}

// get is data_get() with the default for a missing side.
func (e *snapshotEntry) get(key string, missing any) any {
	if e == nil || !e.Has(key) {
		return missing
	}
	return e.Get(key)
}

const hiddenValue = "••••••••"

// compareSnapshots is ConfigurationDiffer::diff() after withoutPreviewVolumes().
func compareSnapshots(previous, current *apiwrite.Map, uuid string) (Change, error) {
	preview := previewVolume(uuid)
	entries := func(snapshot *apiwrite.Map, skipPreview bool) map[string]*snapshotEntry {
		out := map[string]*snapshotEntry{}
		eachItem(snapshot, func(name string, section, entry *apiwrite.Map) {
			key := apiwrite.String(entry.Get("key"))
			if mount, ok := entry.Get("compare_value").(*apiwrite.Map); skipPreview && ok && name == "storage" && strings.HasPrefix(key, "volume_") && preview.MatchString(apiwrite.String(mount.Get("source"))) {
				return
			}
			out[name+"."+key] = &snapshotEntry{Map: entry, section: name, label: section.Get("label")}
		})
		return out
	}
	before, after := entries(previous, true), entries(current, false)
	var keys []string
	for key := range before {
		keys = append(keys, key)
	}
	for key := range after {
		if before[key] == nil {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	var out Change
	for _, key := range keys {
		// Older snapshots have the generated Compose file, which differs after every parse.
		if key == "build.docker_compose" {
			continue
		}
		change, err := entryChange(key, before[key], after[key], len(before) > 0)
		if err != nil {
			return out, err
		}
		if change != nil {
			out.changes = append(out.changes, change)
		}
	}
	return out, nil
}

func entryChange(key string, previous, current *snapshotEntry, known bool) (*apiwrite.Map, error) {
	one, kind := current, "changed"
	switch {
	case current == nil:
		one, kind = previous, "removed"
	case previous == nil:
		kind = "added"
		// A setting that an older snapshot does not have was added to Coolify later, so it did not change.
		if known && current.section != "environment" && current.section != "storage" {
			return nil, nil
		}
	}
	old, err := apiwrite.Encode(previous.get("compare_value", nil))
	if err != nil {
		return nil, err
	}
	now, err := apiwrite.Encode(current.get("compare_value", nil))
	if err != nil || bytes.Equal(old, now) {
		return nil, err
	}
	hidden := apiwrite.Bool(previous.get("sensitive", false)) || apiwrite.Bool(current.get("sensitive", false))
	if one.section == "environment" && !hidden {
		// The deployed variable can be locked or deleted since then, and no snapshot records that.
		before := previous.get("variable_uuid", nil)
		hidden = kind == "removed" || kind == "changed" && (before == nil || before != current.get("variable_uuid", nil))
	}
	impact := one.get("impact", forRedeploy)
	if previous != nil && (previous.section == "environment" || previous.section == "shared_variables") && previous.Get("impact") == forBuild {
		// The deployed image was built with this variable, also when it is for the runtime only now.
		impact = forBuild
	}
	var summary, oldFull, newFull any
	oldDisplay, newDisplay := previous.get("display_value", "-"), current.get("display_value", "-")
	switch {
	case hidden:
		oldDisplay, newDisplay = hiddenValue, hiddenValue
		if previous == nil {
			oldDisplay = "-"
		}
		if current == nil {
			newDisplay = "-"
		}
		if kind == "changed" {
			summary = "Changed"
		}
	case one.get("diff_mode", "") == diffLines && kind == "changed":
		removed, added := changedLines(previous.get("display_full", nil), current.get("display_full", nil))
		if removed != "-" || added != "-" {
			oldDisplay, newDisplay = removed, added
		}
		oldFull, newFull = expandable(apiwrite.String(oldDisplay)), expandable(apiwrite.String(newDisplay))
	default:
		oldFull, newFull = previous.get("display_full", nil), current.get("display_full", nil)
	}
	return apiwrite.M("key", key, "section", one.section, "section_label", one.label, "label", one.Get("label"), "type", kind, "impact", impact,
		"sensitive", hidden, "display_summary", summary, "old_display_value", oldDisplay, "new_display_value", newDisplay, "old_full_value", oldFull, "new_full_value", newFull,
		"expandable", !hidden && (!apiwrite.Blank(oldFull) || !apiwrite.Blank(newFull))), nil
}

func changedLines(before, after any) (removed, added string) {
	lines := func(text any) (out []string) {
		for _, line := range strings.Split(lineBreaks.Replace(apiwrite.String(text)), "\n") {
			if line = strings.TrimRight(line, " \t\n\r\x00\v"); phpvalue.Trim(line) != "" {
				out = append(out, line)
			}
		}
		return out
	}
	without := func(all, other []string) string {
		var out []string
		for _, line := range all {
			if !slices.Contains(other, line) {
				out = append(out, line)
			}
		}
		if out == nil {
			return "-"
		}
		return strings.Join(out, "\n")
	}
	x, y := lines(before), lines(after)
	return without(x, y), without(y, x)
}

var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")
