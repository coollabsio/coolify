package projectconfig

import (
	"app/internal/apiwrite"
)

// LinkView is ProjectConfigController::serializeLink().
func LinkView(u *apiwrite.Unit, link *apiwrite.Record) (*apiwrite.Map, error) {
	link, err := u.Load(linkKind, "id=$1", link.ID()) // The columns with a default of the database.
	if err != nil {
		return nil, err
	}
	l, err := LinkOf(u, link)
	if err != nil {
		return nil, err
	}
	uuid := func(kind string, id any) (any, error) {
		if id == nil {
			return nil, nil
		}
		rec, err := u.Load(kind, "id=$1", id)
		if err != nil || rec == nil {
			return nil, err
		}
		return rec.UUID(), nil
	}
	project, err := u.Load("project", "id=$1", l.Environment.Raw("project_id"))
	if err != nil {
		return nil, err
	}
	server, err := uuid("server", link.Raw("read_server_id"))
	if err != nil {
		return nil, err
	}
	kind := "standalone_docker"
	if link.Raw("destination_type") == `App\Models\SwarmDocker` {
		kind = "swarm_docker"
	}
	destination, err := uuid(kind, link.Raw("destination_id"))
	if err != nil {
		return nil, err
	}
	last, err := uuid(revisionKind, link.Raw("last_applied_revision_id"))
	if err != nil {
		return nil, err
	}
	return apiwrite.M("uuid", link.UUID(), "mode", link.Get("mode"), "project", project.Get("name"), "environment", l.Environment.Get("name"),
		"environment_uuid", l.Environment.UUID(), "repository", link.Get("repository"), "branch", link.Get("branch"), "file_path", link.Get("file_path"),
		"server_uuid", server, "destination_uuid", destination, "auto_apply", link.Get("auto_apply"), "suspended_at", link.Get("suspended_at"),
		"last_applied_revision_uuid", last, "created_at", link.Get("created_at")), nil
}

// RevisionView is ProjectConfigController::serializeRevision().
func RevisionView(revision *apiwrite.Record, sensitive bool) *apiwrite.Map {
	plan := revision.Get("plan")
	if m := object(plan); m != nil && !sensitive {
		plan = WithoutValues(m)
	}
	return apiwrite.M("uuid", revision.UUID(), "trigger", revision.Get("trigger"), "commit_sha", revision.Get("commit_sha"), "file_hash", revision.Get("file_hash"),
		"status", revision.Get("status"), "error", revision.Get("error"), "plan", plan,
		"approved_at", revision.Get("approved_at"), "applied_at", revision.Get("applied_at"), "created_at", revision.Get("created_at"))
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
