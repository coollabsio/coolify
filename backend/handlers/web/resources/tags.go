package resources

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// Tags is the section "Tags".
var Tags = Section{Component: "Tags", Props: tagsProps}

// tags uses the join of the relation. It has no order, so both runtimes show the order that PostgreSQL gives.
func (p *Page) tags() ([]*models.Tag, error) {
	return models.Select[models.Tag](p.Unit.Ctx, "SELECT tags.* FROM tags JOIN taggables ON tags.id=taggables.tag_id WHERE taggables.taggable_id=$1 AND taggables.taggable_type=$2",
		p.Record.ID(), p.Record.Model.Class)
}

// teamTags are the tags of the team. A user whose access is limited by grants gets only the tags of the resources that the grants
// cover.
func (p *Page) teamTags() ([]*models.Tag, error) {
	if p.Access.WholeTeam() {
		return models.List[models.Tag](p.Unit.Ctx, "name", "team_id=$1", p.TeamID)
	}
	projects, environments, resources := p.Access.Scope()
	var tagged []string
	for _, name := range append([]string{"application", "service"}, apiwrite.Databases...) {
		kind := apiwrite.ModelOf(name)
		tagged = append(tagged, fmt.Sprintf(`SELECT t.tag_id FROM taggables t JOIN %s r ON r.id=t.taggable_id JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE t.taggable_type='%s' AND p.team_id=$1 AND r.deleted_at IS NULL AND (p.uuid=ANY($2) OR e.uuid=ANY($3) OR r.uuid=ANY($4))`, kind.Table, kind.Class))
	}
	return models.List[models.Tag](p.Unit.Ctx, "name", "team_id=$1 AND id IN ("+strings.Join(tagged, " UNION ALL ")+")", p.TeamID, projects, environments, resources)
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
		all, err := p.teamTags()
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
	for _, name := range strings.Split(phpvalue.Trim(in.Text("newTags")), " ") {
		name = asciiLower(apiwrite.StripTags(name))
		label := "Tag <span class='dark:text-warning'>" + name + "</span> "
		if len(name) < 2 {
			refuse("Invalid tag.", label+"is invalid. Min length is 2.")
			continue
		}
		found, err := models.First[models.Tag](p.Unit.Ctx, "id", "team_id=$1 AND name=$2", p.TeamID, name)
		if err != nil {
			return nil, err
		}
		if found != nil {
			attached, err := p.hasTag(found.ID)
			if err != nil {
				return nil, err
			}
			if attached {
				refuse("Duplicate tags.", label+"already added.")
				continue
			}
		} else {
			if !p.Access.Allows("write", "", "", "") {
				refuse("Insufficient permissions.", "Tag <span class='dark:text-warning'>"+E(name)+"</span> does not exist, and you do not have permission to create team tags.")
				continue
			}
			if found, err = models.Create[models.Tag](p.Unit.Ctx, apiwrite.M("name", name, "team_id", p.TeamID)); err != nil {
				return nil, err
			}
		}
		if err := p.attach(found.ID); err != nil {
			return nil, err
		}
	}
	return Toasts(p.Context, inertia.P("saved", true), toasts...)
}

// asciiLower is strtolower().
func asciiLower(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
}

func (p *Page) hasTag(id int64) (bool, error) {
	return p.Unit.Exists("taggables WHERE tag_id=$1 AND taggable_type=$2 AND taggable_id=$3", id, p.Record.Model.Class, p.Record.ID())
}

func (p *Page) attach(tag int64) error {
	_, err := p.Unit.Tx.ExecContext(p.Unit.Ctx, "INSERT INTO taggables(tag_id,taggable_id,taggable_type) VALUES($1,$2,$3)", tag, p.Record.ID(), p.Record.Model.Class)
	return err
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
	tags, err := p.teamTags()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(tags, func(tag *models.Tag) bool { return tag.ID == id })
	if i < 0 {
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: fmt.Sprintf(`No query results for model [App\Models\Tag] %d`, id)}
	}
	if attached, err := p.hasTag(id); err != nil {
		return nil, err
	} else if attached {
		return Toasts(p.Context, nil, Toast{"error", "Duplicate tags.", "Tag <span class='dark:text-warning'>" + E(tags[i].Name) + "</span> already added."})
	}
	if err := p.attach(id); err != nil {
		return nil, err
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
