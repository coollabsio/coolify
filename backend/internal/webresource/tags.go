package webresource

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webplace"
)

func init() {
	AddSection(Section{Routes: []string{"project.application.tags", "project.database.tags", "project.service.tags"}, Component: "Tags", Props: tagsProps})
	AddAction(Every, "tags.add", Action("update", addTags))
	AddAction(Every, "tags.attach", Action("update", attachTag))
	AddAction(Every, "tags.detach", Action("update", detachTag))
}

// tags uses the join of the relation. It has no order, so both runtimes show the order that PostgreSQL gives.
func (p *Page) tags() ([]*apiwrite.Record, error) {
	rows, err := p.Unit.Tx.QueryContext(p.Unit.Ctx, "SELECT tags.id FROM tags INNER JOIN taggables ON tags.id=taggables.tag_id WHERE taggables.taggable_id=$1 AND taggables.taggable_type=$2", p.Record.ID(), p.Record.Model.Class)
	if err != nil {
		return nil, err
	}
	var order []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		order = append(order, id)
	}
	if err := rows.Err(); err != nil || len(order) == 0 {
		return nil, err
	}
	tags, err := p.Unit.List("tag", "id", "id=ANY($1)", order)
	slices.SortFunc(tags, func(a, b *apiwrite.Record) int { return slices.Index(order, a.ID()) - slices.Index(order, b.ID()) })
	return tags, err
}

// teamTags lists the tags of the team that match where, which can use parameters from $6. A user whose access is limited by
// grants gets only the tags of the resources that the grants cover.
func (p *Page) teamTags(where string, args ...any) ([]*apiwrite.Record, error) {
	var tagged []string
	for _, kind := range append([]string{"application", "service"}, apiwrite.Databases...) {
		model := apiwrite.ModelOf(kind)
		tagged = append(tagged, fmt.Sprintf(`SELECT t.tag_id FROM taggables t JOIN %s r ON r.id=t.taggable_id JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE t.taggable_type='%s' AND p.team_id=$1 AND r.deleted_at IS NULL AND (p.uuid=ANY($3) OR e.uuid=ANY($4) OR r.uuid=ANY($5))`, model.Table, model.Class))
	}
	projects, environments, resources := p.Access.Scope()
	return p.Unit.List("tag", "name", "team_id=$1 AND ("+where+") AND ($2 OR id IN ("+strings.Join(tagged, " UNION ALL ")+"))",
		append([]any{p.TeamID, p.Access.WholeTeam(), projects, environments, resources}, args...)...)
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
	row := func(tag *apiwrite.Record) inertia.Props { return inertia.P("id", tag.ID(), "name", tag.Get("name")) }
	shown, available := []inertia.Props{}, []inertia.Props{}
	for _, tag := range assigned {
		shown = append(shown, row(tag))
	}
	if update {
		all, err := p.teamTags("TRUE")
		if err != nil {
			return nil, err
		}
		for _, tag := range all {
			if !slices.ContainsFunc(assigned, func(other *apiwrite.Record) bool { return other.ID() == tag.ID() }) {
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

func addTags(p *Page) (*webauth.Response, error) {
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
		found, err := webplace.First(p.Unit, "tag", "id", "team_id=$1 AND name=$2", p.TeamID, name)
		if err != nil {
			return nil, err
		}
		if found != nil {
			attached, err := p.hasTag(found.ID())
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
			if found, err = p.Unit.Create("tag", apiwrite.M("name", name, "team_id", p.TeamID)); err != nil {
				return nil, err
			}
		}
		if err := p.attach(found.ID()); err != nil {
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

func attachTag(p *Page) (*webauth.Response, error) {
	id, err := p.submittedID()
	if err != nil {
		return nil, err
	}
	tags, err := p.teamTags("id=$6", id)
	if err != nil {
		return nil, err
	}
	if len(tags) == 0 {
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: fmt.Sprintf(`No query results for model [App\Models\Tag] %d`, id)}
	}
	if attached, err := p.hasTag(id); err != nil {
		return nil, err
	} else if attached {
		return Toasts(p.Context, nil, Toast{"error", "Duplicate tags.", "Tag <span class='dark:text-warning'>" + E(tags[0].Text("name")) + "</span> already added."})
	}
	if err := p.attach(id); err != nil {
		return nil, err
	}
	return Success(p.Context, "Tag added.")
}

func detachTag(p *Page) (*webauth.Response, error) {
	id, err := p.submittedID()
	if err != nil {
		return nil, err
	}
	if _, err := p.Unit.Tx.ExecContext(p.Unit.Ctx, "DELETE FROM taggables WHERE tag_id=$1 AND taggable_type=$2 AND taggable_id=$3", id, p.Record.Model.Class, p.Record.ID()); err != nil {
		return nil, err
	}
	return Success(p.Context, "Tag removed.")
}
