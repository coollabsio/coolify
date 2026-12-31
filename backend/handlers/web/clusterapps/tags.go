package clusterapps

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

const (
	tagStackClass = `App\Models\NodeStack`

	tagApplicationRoute = "project.cluster-application.tags"
	tagStackRoute       = "project.cluster-stack.tags"
)

// tags is the section "Tags" of an application, a database or a service of a stack.
func (p *page) tags() (inertia.Props, error) {
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	urls := inertia.P(
		"add", p.link(tagApplicationRoute+".add"),
		"attach", p.link(tagApplicationRoute+".attach"),
		"detach", p.link(tagApplicationRoute+".detach"),
	)
	return tagSectionProps(p.unit, p.access, p.workload.TeamID, p.workload.ID, class, update, urls)
}

// tags is the section "Tags" of a stack.
func (p *stackPage) tags() (inertia.Props, error) {
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	urls := inertia.P(
		"add", p.link(tagStackRoute+".add"),
		"attach", p.link(tagStackRoute+".attach"),
		"detach", p.link(tagStackRoute+".detach"),
	)
	return tagSectionProps(p.unit, p.access, p.stack.TeamID, p.stack.ID, tagStackClass, update, urls)
}

// tagSectionProps is TagsSection::props().
func tagSectionProps(unit *apiwrite.Unit, access *webauth.Access, team, id int64, class string, update bool, urls inertia.Props) (inertia.Props, error) {
	assigned, err := tagAssigned(unit.Ctx, id, class)
	if err != nil {
		return nil, err
	}
	row := func(tag *models.Tag) inertia.Props { return inertia.P("id", tag.ID, "name", tag.Name) }
	shown, available := []inertia.Props{}, []inertia.Props{}
	for _, tag := range assigned {
		shown = append(shown, row(tag))
	}
	if update {
		all, err := tagTeamTags(unit.Ctx, team, access)
		if err != nil {
			return nil, err
		}
		for _, tag := range all {
			if !slices.ContainsFunc(assigned, func(other *models.Tag) bool { return other.ID == tag.ID }) {
				available = append(available, row(tag))
			}
		}
	}
	return inertia.P(
		"canUpdate", update,
		"canCreateTags", access != nil && access.Allows("write", "", "", ""),
		"assigned", shown,
		"available", available,
		"urls", urls,
	), nil
}

// tagAssigned are the tags of the resource, ordered by name.
func tagAssigned(ctx context.Context, id int64, class string) ([]*models.Tag, error) {
	return models.Select[models.Tag](ctx, "SELECT tags.* FROM tags JOIN taggables ON tags.id=taggables.tag_id WHERE taggables.taggable_id=$1 AND taggables.taggable_type=$2 ORDER BY tags.name", id, class)
}

// tagTeamTags is Tag::visibleInTeam() in the team of the resource. A user whose access is limited by grants sees only the
// tags of the resources that the grants cover, including cluster workloads and stacks.
func tagTeamTags(ctx context.Context, team int64, access *webauth.Access) ([]*models.Tag, error) {
	if access == nil || access.WholeTeam() {
		return models.ListOwned[models.Tag](ctx, team, "name", "true")
	}
	projects, environments, resources := access.Scope()
	var tagged []string
	for _, name := range append([]string{"application", "service"}, apiwrite.Databases...) {
		kind := apiwrite.ModelOf(name)
		tagged = append(tagged, fmt.Sprintf(`SELECT t.tag_id FROM taggables t JOIN %s r ON r.id=t.taggable_id JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE t.taggable_type='%s' AND p.team_id=$1 AND r.deleted_at IS NULL AND (p.uuid=ANY($2) OR e.uuid=ANY($3) OR r.uuid=ANY($4))`, kind.Table, kind.Class))
	}
	tagged = append(tagged,
		`SELECT t.tag_id FROM taggables t JOIN node_workloads w ON w.id=t.taggable_id JOIN environments e ON e.id=w.environment_id JOIN projects p ON p.id=e.project_id
 WHERE t.taggable_type='`+class+`' AND p.team_id=$1 AND (p.uuid=ANY($2) OR e.uuid=ANY($3) OR w.uuid=ANY($4)
 OR w.preview_of_id IN (SELECT id FROM node_workloads WHERE uuid=ANY($4))
 OR w.node_stack_id IN (SELECT id FROM node_stacks WHERE uuid=ANY($4)))`,
		fmt.Sprintf(`SELECT t.tag_id FROM taggables t JOIN node_stacks s ON s.id=t.taggable_id JOIN environments e ON e.id=s.environment_id JOIN projects p ON p.id=e.project_id
 WHERE t.taggable_type='%s' AND p.team_id=$1 AND (p.uuid=ANY($2) OR e.uuid=ANY($3) OR s.uuid=ANY($4))`, tagStackClass))
	return models.ListOwned[models.Tag](ctx, team, "name", "id IN ("+strings.Join(tagged, " UNION ALL ")+")", projects, environments, resources)
}

// tagHas tells whether the resource already has the tag.
func tagHas(unit *apiwrite.Unit, id int64, class string, tag int64) (bool, error) {
	return unit.Exists("taggables WHERE tag_id=$1 AND taggable_type=$2 AND taggable_id=$3", tag, class, id)
}

func tagAttachID(unit *apiwrite.Unit, id int64, class string, tag int64) error {
	_, err := unit.Tx.ExecContext(unit.Ctx, "INSERT INTO taggables(tag_id,taggable_id,taggable_type) VALUES($1,$2,$3)", tag, id, class)
	return err
}

// tagSubmittedID is a validated 'id' => ['required', 'integer'].
func tagSubmittedID(c *webauth.Context) (int64, error) {
	in := c.Form()
	errs := in.Validate(nil, apiwrite.F("id", "required|integer"))
	if errs.Any() {
		return 0, webauth.Errors(errs)
	}
	return apiwrite.Int(in.Get("id")), nil
}

// tagAdd is TagsSection::add() and AddResourceTags::handle() in the team of the resource.
func tagAdd(c *webauth.Context, unit *apiwrite.Unit, access *webauth.Access, team, id int64, class string) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("newTags", "required|string|min:2")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	var toasts []resources.Toast
	refuse := func(title, text string) {
		toasts = append(toasts, resources.Toast{Type: "error", Title: title, Text: text})
	}
	for _, name := range strings.Split(phpvalue.Trim(in.Text("newTags")), " ") {
		name = phpvalue.ASCIILower(apiwrite.StripTags(name))
		label := "Tag <span class='dark:text-warning'>" + name + "</span> "
		if len(name) < 2 {
			refuse("Invalid tag.", label+"is invalid. Min length is 2.")
			continue
		}
		found, err := models.FirstOwned[models.Tag](unit.Ctx, team, "id", "name=$2", name)
		if err != nil {
			return nil, err
		}
		if found != nil {
			attached, err := tagHas(unit, id, class, found.ID)
			if err != nil {
				return nil, err
			}
			if attached {
				refuse("Duplicate tags.", label+"already added.")
				continue
			}
		} else {
			if access == nil || !access.Allows("write", "", "", "") {
				refuse("Insufficient permissions.", "Tag <span class='dark:text-warning'>"+phpvalue.EscapeHTML(name)+"</span> does not exist, and you do not have permission to create team tags.")
				continue
			}
			if found, err = models.Create[models.Tag](unit.Ctx, apiwrite.M("name", name, "team_id", team)); err != nil {
				return nil, err
			}
		}
		if err := tagAttachID(unit, id, class, found.ID); err != nil {
			return nil, err
		}
	}
	return resources.Toasts(c, inertia.P("saved", true), toasts...)
}

// tagAttach is TagsSection::attach(): assigns an existing tag of the team of the resource.
func tagAttach(c *webauth.Context, unit *apiwrite.Unit, access *webauth.Access, team, id int64, class string) (*webauth.Response, error) {
	tagID, err := tagSubmittedID(c)
	if err != nil {
		return nil, err
	}
	tags, err := tagTeamTags(unit.Ctx, team, access)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(tags, func(tag *models.Tag) bool { return tag.ID == tagID })
	if i < 0 {
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: fmt.Sprintf(`No query results for model [App\Models\Tag] %d`, tagID)}
	}
	if attached, err := tagHas(unit, id, class, tagID); err != nil {
		return nil, err
	} else if attached {
		return resources.Toasts(c, nil, resources.Toast{Type: "error", Title: "Duplicate tags.", Text: "Tag <span class='dark:text-warning'>" + phpvalue.EscapeHTML(tags[i].Name) + "</span> already added."})
	}
	if err := tagAttachID(unit, id, class, tagID); err != nil {
		return nil, err
	}
	return resources.Success(c, "Tag added.")
}

// tagDetach is TagsSection::detach(). The tag stays, also without resources. Delete it on the Tags page.
func tagDetach(c *webauth.Context, unit *apiwrite.Unit, id int64, class string) (*webauth.Response, error) {
	tagID, err := tagSubmittedID(c)
	if err != nil {
		return nil, err
	}
	if _, err := unit.Tx.ExecContext(unit.Ctx, "DELETE FROM taggables WHERE tag_id=$1 AND taggable_type=$2 AND taggable_id=$3", tagID, class, id); err != nil {
		return nil, err
	}
	return resources.Success(c, "Tag removed.")
}

// AddTags is TagsSection::add() of a cluster application, database or service.
var AddTags = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	return tagAdd(p.Context, p.unit, p.access, p.workload.TeamID, p.workload.ID, class)
})

// AttachTag is TagsSection::attach() of a cluster application, database or service.
var AttachTag = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	return tagAttach(p.Context, p.unit, p.access, p.workload.TeamID, p.workload.ID, class)
})

// DetachTag is TagsSection::detach() of a cluster application, database or service.
var DetachTag = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	return tagDetach(p.Context, p.unit, p.workload.ID, class)
})

// AddStackTags is TagsSection::add() of a stack.
var AddStackTags = openedStack(func(p *stackPage) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	return tagAdd(p.Context, p.unit, p.access, p.stack.TeamID, p.stack.ID, tagStackClass)
})

// AttachStackTag is TagsSection::attach() of a stack.
var AttachStackTag = openedStack(func(p *stackPage) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	return tagAttach(p.Context, p.unit, p.access, p.stack.TeamID, p.stack.ID, tagStackClass)
})

// DetachStackTag is TagsSection::detach() of a stack.
var DetachStackTag = openedStack(func(p *stackPage) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	return tagDetach(p.Context, p.unit, p.stack.ID, tagStackClass)
})
