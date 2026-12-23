package deployqueue

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
)

// restartCommit is Application::restartCommit(): the commit of the last
// successful deployment, so that a restart keeps a rollback. It is empty when
// the source changed since then, or when nobody knows.
func restartCommit(u *apiwrite.Unit, app *apiwrite.Record) (string, error) {
	last, err := u.List(kind, "created_at DESC,id DESC LIMIT 1", "application_id=$1 AND status='finished' AND pull_request_id=0", apiwrite.String(app.ID()))
	if err != nil || len(last) == 0 {
		return "", err
	}
	commit := last[0].Text("commit")
	previous := snapshotItems(u, last[0].Raw("configuration_snapshot"))
	if apiwrite.Blank(commit) || commit == "HEAD" || previous == nil {
		return "", nil
	}
	current := map[string]any{}
	for _, field := range []string{"git_repository", "git_branch", "git_commit_sha", "source_id", "source_type", "private_key_id"} {
		current["source."+field] = app.Raw(field)
	}
	for _, field := range []string{"docker_registry_image_name", "docker_registry_image_tag"} {
		current["runtime."+field] = app.Raw(field)
	}
	for key, value := range current {
		if value == "" {
			value = nil
		}
		old, tracked := previous[key]
		// An older snapshot does not have a setting that was added later.
		if (tracked || len(previous) == 0) && old != value {
			return "", nil
		}
	}
	for key, old := range previous {
		if _, known := current[key]; !known && strings.HasPrefix(key, "source.") && old != nil {
			return "", nil
		}
	}
	return commit, nil
}

// snapshotItems reads the compare values of a configuration snapshot by section
// and key. The result is nil without a snapshot.
func snapshotItems(u *apiwrite.Unit, raw any) map[string]any {
	if apiwrite.String(raw) == "" {
		return nil
	}
	text, err := cryptreader.String(u.Crypt, apiwrite.String(raw))
	if err != nil {
		// A snapshot from before the encryption of this column.
		text = apiwrite.String(raw)
	}
	value, err := apiwrite.Decode([]byte(text))
	snapshot, ok := value.(*apiwrite.Map)
	if err != nil || !ok || snapshot.Len() == 0 {
		return nil
	}
	items := map[string]any{}
	sections, _ := snapshot.Get("sections").(*apiwrite.Map)
	for _, name := range sections.Keys() {
		section, _ := sections.Get(name).(*apiwrite.Map)
		list, _ := section.Get("items").([]any)
		for _, item := range list {
			if m, ok := item.(*apiwrite.Map); ok {
				items[name+"."+apiwrite.String(m.Get("key"))] = m.Get("compare_value")
			}
		}
	}
	return items
}
