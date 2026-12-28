package projectconfig

import (
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

// LinkView is ProjectConfigController::serializeLink().
func LinkView(u *apiwrite.Unit, link *models.EnvironmentConfigLink) (*apiwrite.Map, error) {
	link, err := models.Load[models.EnvironmentConfigLink](u.Ctx, "id=$1", link.ID) // The columns with a default of the database.
	if err != nil {
		return nil, err
	}
	l, err := LinkOf(u, link)
	if err != nil {
		return nil, err
	}
	uuid := func(kind string, id *int64) (any, error) {
		if id == nil {
			return nil, nil
		}
		rec, err := u.Load(kind, "id=$1", id)
		if err != nil || rec == nil {
			return nil, err
		}
		return rec.UUID(), nil
	}
	project, err := models.Load[models.Project](u.Ctx, "id=$1", l.Environment.ProjectID)
	if err != nil {
		return nil, err
	}
	server, err := uuid("server", link.ReadServerID)
	if err != nil {
		return nil, err
	}
	kind := "standalone_docker"
	if phpvalue.OrEmpty(link.DestinationType) == `App\Models\SwarmDocker` {
		kind = "swarm_docker"
	}
	destination, err := uuid(kind, link.DestinationID)
	if err != nil {
		return nil, err
	}
	last, err := uuid("environment_config_revision", link.LastAppliedRevisionID)
	if err != nil {
		return nil, err
	}
	return apiwrite.M("uuid", link.UUID, "mode", link.Mode, "project", project.Name, "environment", l.Environment.Name,
		"environment_uuid", l.Environment.UUID, "repository", link.Repository, "branch", link.Branch, "file_path", link.FilePath,
		"server_uuid", server, "destination_uuid", destination, "auto_apply", link.AutoApply, "suspended_at", models.JSONTime(link.SuspendedAt),
		"last_applied_revision_uuid", last, "created_at", models.JSONTime(link.CreatedAt)), nil
}

// RevisionView is ProjectConfigController::serializeRevision().
func RevisionView(revision *models.EnvironmentConfigRevision, sensitive bool) *apiwrite.Map {
	plan := revision.Plan.Decode()
	if m := object(plan); m != nil && !sensitive {
		plan = WithoutValues(m)
	}
	return apiwrite.M("uuid", revision.UUID, "trigger", revision.Trigger, "commit_sha", revision.CommitSha, "file_hash", revision.FileHash,
		"status", revision.Status, "error", revision.Error, "plan", plan,
		"approved_at", models.JSONTime(revision.ApprovedAt), "applied_at", models.JSONTime(revision.AppliedAt), "created_at", models.JSONTime(revision.CreatedAt))
}

// WithoutValues is ConfigPlanView::withoutValues(): the plan for a reader without access to sensitive data.
func WithoutValues(plan *apiwrite.Map) *apiwrite.Map {
	hidden := apiwrite.M()
	for _, key := range plan.Keys() {
		hidden.Set(key, plan.Get(key))
	}
	changes := []any{}
	list, _ := plan.Get("changes").([]any)
	for _, item := range list {
		change := apiwrite.M("secret", true, "from", nil, "to", nil)
		if from := object(item); from != nil {
			for _, key := range from.Keys() {
				if !change.Has(key) {
					change.Set(key, from.Get(key))
				}
			}
		}
		changes = append(changes, change)
	}
	hidden.Set("changes", changes)
	return hidden
}

func object(value any) *apiwrite.Map {
	m, _ := value.(*apiwrite.Map)
	return m
}
