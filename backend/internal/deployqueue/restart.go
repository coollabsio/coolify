package deployqueue

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

// RestartCommit is Application::RestartCommit(): the commit of the last
// successful deployment, so that a restart keeps a rollback. It is empty when
// the source changed since then, or when nobody knows.
func RestartCommit(u *apiwrite.Unit, app *models.Application) (string, error) {
	last, err := models.List[models.ApplicationDeploymentQueue](u.Ctx, "created_at DESC,id DESC LIMIT 1", "application_id=$1 AND status='finished' AND pull_request_id=0", apiwrite.String(app.ID))
	if err != nil || len(last) == 0 {
		return "", err
	}
	commit := last[0].Commit
	previous := snapshotItems(u, last[0].ConfigurationSnapshot)
	if apiwrite.Blank(commit) || commit == "HEAD" || previous == nil {
		return "", nil
	}
	current := map[string]any{
		"source.git_repository": app.GitRepository, "source.git_branch": app.GitBranch, "source.git_commit_sha": app.GitCommitSha,
		"source.source_id": phpvalue.Nullable(app.SourceID), "source.source_type": phpvalue.Nullable(app.SourceType),
		"source.private_key_id":              phpvalue.Nullable(app.PrivateKeyID),
		"runtime.docker_registry_image_name": phpvalue.Nullable(app.DockerRegistryImageName),
		"runtime.docker_registry_image_tag":  phpvalue.Nullable(app.DockerRegistryImageTag),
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
func snapshotItems(u *apiwrite.Unit, raw *models.Secret) map[string]any {
	if raw == nil || *raw == "" {
		return nil
	}
	text, err := raw.Open(u.Crypt)
	if err != nil {
		// A snapshot from before the encryption of this column.
		text = string(*raw)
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
