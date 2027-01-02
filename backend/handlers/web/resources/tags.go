package resources

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/tags"
	"app/internal/webauth"
	"app/models"
)

// Tags is the section "Tags".
var Tags = Section{Component: "Tags", Props: tagsProps}

func (p *Page) tags() ([]*models.Tag, error) {
	return models.Select[models.Tag](p.Unit.Ctx, "SELECT tags.* FROM tags JOIN taggables ON tags.id=taggables.tag_id WHERE taggables.taggable_id=$1 AND taggables.taggable_type=$2 AND tags.team_id=$3 ORDER BY tags.name",
		p.Record.ID(), p.Record.Model.Class, p.TeamID)
}

func (p *Page) teamTags(names []string) ([]*models.Tag, error) {
	var scopes []tags.Scope
	if !p.Access.WholeTeam() {
		projects, environments, resources := p.Access.Scope()
		scopes = []tags.Scope{{Projects: projects, Environments: environments, Resources: resources}}
	}
	return tags.Visible(p.Unit.Ctx, p.TeamID, scopes, names)
}

func tagsProps(p *Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	assigned, err := p.tags()
	if err != nil {
		return nil, err
	}
	row := func(tag *models.Tag) inertia.Props { return inertia.P("id", tag.ID, "name", tag.Name) }
	shown, available := []inertia.Props{}, []inertia.Props{}
	for _, tag := range assigned {
		shown = append(shown, row(tag))
	}
	if update {
		all, err := p.teamTags(nil)
		if err != nil {
			return nil, err
		}
		for _, tag := range all {
			if !slices.ContainsFunc(assigned, func(other *models.Tag) bool { return other.ID == tag.ID }) {
				available = append(available, row(tag))
			}
		}
	}
	return inertia.P("canUpdate", update, "canCreateTags", p.Access.Allows("write", "", "", ""), "assigned", shown, "available", available,
		"urls", inertia.P("add", p.Link("tags.add"), "attach", p.Link("tags.attach"), "detach", p.Link("tags.detach"))), nil
}

// invalid makes the validation error of a form, or nil.
func invalid(errs *apiwrite.Errors) error {
	if errs.Any() {
		return webauth.Errors(errs)
	}
	return nil
}

func AddTags(p *Page) (*webauth.Response, error) {
	in := p.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("newTags", "required|string|min:2"))); err != nil {
		return nil, err
	}
	var toasts []Toast
	refuse := func(title, text string) { toasts = append(toasts, Toast{"error", title, text}) }
	names := strings.Fields(in.Text("newTags"))
	for i, raw := range names {
		names[i] = tags.Sanitize(raw)
	}
	visible, err := p.teamTags(names)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]*models.Tag, len(visible))
	for _, tag := range visible {
		byName[tag.Name] = tag
	}
	for _, name := range names {
		label := "Tag <span class='dark:text-warning'>" + phpvalue.EscapeHTML(name) + "</span> "
		if reason := tags.InvalidName(name); reason != "" {
			refuse("Invalid tag.", label+reason)
			continue
		}
		tag := byName[name]
		if tag == nil {
			if !p.Access.Allows("write", "", "", "") {
				refuse("Insufficient permissions.", "You cannot add this tag.")
				continue
			}
			tag, _, err = tags.Create(p.Unit, p.TeamID, name)
			if err != nil {
				return nil, err
			}
			byName[name] = tag
		}
		added, err := tags.Attach(p.Unit, p.Record, tag.ID)
		if err != nil {
			return nil, err
		}
		if !added {
			refuse("Duplicate tags.", label+"already added.")
		}
	}
	return Toasts(p.Context, inertia.P("saved", true), toasts...)
}

// submittedID is a validated 'id' => ['required', 'integer'].
func (p *Page) submittedID() (int64, error) {
	in := p.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("id", "required|integer"))); err != nil {
		return 0, err
	}
	return apiwrite.Int(in.Get("id")), nil
}

func AttachTag(p *Page) (*webauth.Response, error) {
	id, err := p.submittedID()
	if err != nil {
		return nil, err
	}
	visible, err := p.teamTags(nil)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(visible, func(tag *models.Tag) bool { return tag.ID == id })
	if i < 0 {
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: fmt.Sprintf(`No query results for model [App\Models\Tag] %d`, id)}
	}
	if added, err := tags.Attach(p.Unit, p.Record, id); err != nil {
		return nil, err
	} else if !added {
		return Toasts(p.Context, nil, Toast{"error", "Duplicate tags.", "Tag <span class='dark:text-warning'>" + phpvalue.EscapeHTML(visible[i].Name) + "</span> already added."})
	}
	return Success(p.Context, "Tag added.")
}

func DetachTag(p *Page) (*webauth.Response, error) {
	id, err := p.submittedID()
	if err != nil {
		return nil, err
	}
	if _, err := p.Unit.Tx.ExecContext(p.Unit.Ctx, "DELETE FROM taggables WHERE tag_id=$1 AND taggable_type=$2 AND taggable_id=$3", id, p.Record.Model.Class, p.Record.ID()); err != nil {
		return nil, err
	}
	return Success(p.Context, "Tag removed.")
}
