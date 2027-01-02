package resourcepage

import (
	"slices"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/composestore"
)

func AuditPart(p *resources.Page, action string, part *apiwrite.Record, more ...any) error {
	kind := part.Model.Type
	return p.Unit.Audit("ui."+kind+"."+action, apiwrite.M(append([]any{"team_id", p.TeamID, "service_uuid", p.Record.UUID(), "service_name", p.Record.Get("name"),
		kind + "_uuid", part.UUID(), kind + "_name", part.Get("name")}, more...)...))
}

// StorePart saves a part and records its changed fields.
func StorePart(p *resources.Page, part *apiwrite.Record, more ...any) error {
	// PHP compares the saved image with itself (BaseModel::image()), so a new image is not in the audit event.
	changed := slices.DeleteFunc(part.ChangedFields(), func(field string) bool { return field == "image" })
	if err := p.Unit.Save(part); err != nil {
		return err
	}
	if len(changed) > 0 {
		if err := AuditPart(p, "updated", part, append([]any{"changed_fields", changed}, more...)...); err != nil {
			return err
		}
	}
	return p.Unit.Refresh(part)
}

// UpdatePartCompose is updateCompose(). PHP changes another copy of the service, so p.Record keeps the previous image
// for the parse that follows.
func UpdatePartCompose(p *resources.Page, part *apiwrite.Record) error {
	service, err := p.Unit.Load("service", "id=$1", p.Record.ID())
	if err != nil {
		return err
	}
	store, err := composestore.LoadService(p.Unit, service)
	if err != nil {
		return err
	}
	return store.UpdateCompose(store.Part(part))
}
