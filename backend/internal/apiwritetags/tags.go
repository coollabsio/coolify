// Package apiwritetags ports the write actions of TagsController and
// HandlesTagsApi. It is the reference area for internal/apiwrite.
package apiwritetags

import (
	"slices"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

func Create(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeTeam("write", ""); err != nil {
		return nil, err
	}
	name, err := tagName(c)
	if err != nil {
		return nil, err
	}
	taken, err := c.Exists("tags WHERE team_id=$1 AND name=$2", c.P.TeamID, name)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, errDuplicate
	}
	tag, err := c.Create("tag", apiwrite.M("name", name, "team_id", c.P.TeamID))
	if err != nil {
		return nil, duplicate(err)
	}
	if err := c.Audit("api.tag.created", auditContext(c, tag)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, serialize(tag))
}

func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	name, err := tagName(c)
	if err != nil {
		return nil, err
	}
	tag, err := find(c, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.AuthorizeTeam("write", ""); err != nil {
		return nil, err
	}
	taken, err := c.Exists("tags WHERE team_id=$1 AND name=$2 AND id<>$3", c.P.TeamID, name, tag.ID())
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, errDuplicate
	}
	if err := tag.Set("name", name); err != nil {
		return nil, err
	}
	if err := c.Save(tag); err != nil {
		return nil, duplicate(err)
	}
	context := auditContext(c, tag)
	context.Set("changed_fields", []string{"name"})
	if err := c.Audit("api.tag.updated", context); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, serialize(tag))
}

func Delete(c *apiwrite.Call) (*apiwrite.Response, error) {
	tag, err := find(c, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.AuthorizeTeam("write", ""); err != nil {
		return nil, err
	}
	if err := c.Delete(tag); err != nil {
		return nil, err
	}
	if err := c.Audit("api.tag.deleted", auditContext(c, tag)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Tag deleted.")
}

// Attach adds tags to an application, service or database. A new name also
// creates a team tag, which needs team-wide write.
func Attach(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		resource, err := c.Find(kind, c.Param("uuid"))
		if err != nil {
			return nil, err
		}
		if err := c.Authorize("update", resource); err != nil {
			return nil, err
		}
		if in.Has("tag_name") && in.Has("tag_names") {
			return nil, apiwrite.InvalidField("tag_name", "Provide either tag_name or tag_names, not both.")
		}
		errs := in.Validate(nil,
			apiwrite.F("tag_name", "required_without:tag_names|string"),
			apiwrite.F("tag_names", "required_without:tag_name|array|min:1"),
			apiwrite.F("tag_names.*", "string"),
		).Extra(in, "tag_name", "tag_names")
		if errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		names := Normalize(in.Get("tag_names"), in.Get("tag_name"))
		if slices.ContainsFunc(names, tooShort) {
			return nil, apiwrite.InvalidField("tag_name", "Each tag name must be at least 2 characters after sanitization.")
		}
		if err := AttachNames(c, resource, names); err != nil {
			return nil, err
		}
		tags, err := c.List("tag", "id", "id IN (SELECT tag_id FROM taggables WHERE taggable_id=$1 AND taggable_type=$2)", resource.ID(), resource.Model.Class)
		if err != nil {
			return nil, err
		}
		body := []any{}
		for _, tag := range tags {
			body = append(body, serialize(tag))
		}
		return apiwrite.JSON(201, body)
	}
}

func Detach(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		resource, err := c.Find(kind, c.Param("uuid"))
		if err != nil {
			return nil, err
		}
		if err := c.Authorize("update", resource); err != nil {
			return nil, err
		}
		tag, err := find(c, c.Param("tag_uuid"))
		if err != nil {
			return nil, err
		}
		result, err := c.Tx.ExecContext(c.Ctx, "DELETE FROM taggables WHERE tag_id=$1 AND taggable_id=$2 AND taggable_type=$3", tag.ID(), resource.ID(), resource.Model.Class)
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return nil, apiwrite.FailMessage(404, "Tag not found on resource.")
		}
		return apiwrite.Message(200, "Tag removed.")
	}
}

// AttachNames is authorizeNewTags() and then attachTagsToResource(). The routes
// that create a resource with a "tags" field use it too.
func AttachNames(c *apiwrite.Call, resource *apiwrite.Resource, names []string) error {
	existing, err := c.List("tag", "id", "team_id=$1 AND name=ANY($2)", c.P.TeamID, names)
	if err != nil {
		return err
	}
	if len(existing) < len(names) {
		if err := c.AuthorizeTeam("write", ""); err != nil {
			return err
		}
	}
	for _, name := range names {
		i := slices.IndexFunc(existing, func(tag *apiwrite.Record) bool { return tag.Text("name") == name })
		var tag *apiwrite.Record
		if i >= 0 {
			tag = existing[i]
		} else {
			// createOrFirst(): another request can create the tag first.
			err := c.Savepoint(func() (err error) {
				tag, err = c.Create("tag", apiwrite.M("team_id", c.P.TeamID, "name", name))
				return err
			})
			if apiwrite.IsUniqueViolation(err) {
				tag, err = c.Load("tag", "team_id=$1 AND name=$2", c.P.TeamID, name)
			}
			if err != nil {
				return err
			}
		}
		if _, err := c.Tx.ExecContext(c.Ctx, "INSERT INTO taggables(tag_id,taggable_id,taggable_type) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", tag.ID(), resource.ID(), resource.Model.Class); err != nil {
			return err
		}
	}
	return nil
}

// Normalize is normalizeTagNames() for a list, or for one name without a list.
func Normalize(list, single any) []string {
	items, _ := list.([]any)
	if m, ok := list.(*apiwrite.Map); ok {
		for _, key := range m.Keys() {
			items = append(items, m.Get(key))
		}
	}
	if list == nil {
		items = []any{single}
	}
	names := []string{}
	for _, item := range items {
		if name := normalize(item); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func normalize(name any) string {
	return apiwrite.Lower(phpvalue.Trim(apiwrite.StripTags(apiwrite.String(name))))
}

func tooShort(name string) bool { return utf8.RuneCountInString(name) < 2 }

func tagName(c *apiwrite.Call) (string, error) {
	in, err := c.Body()
	if err != nil {
		return "", err
	}
	if errs := in.Validate(nil, apiwrite.F("name", "required|string|min:2|max:255")).Extra(in, "name"); errs.Any() {
		return "", apiwrite.Invalid(errs)
	}
	name := normalize(in.Get("name"))
	if tooShort(name) {
		return "", apiwrite.InvalidField("name", "The tag name must be at least 2 characters after sanitization.")
	}
	return name, nil
}

func find(c *apiwrite.Call, uuid string) (*apiwrite.Record, error) {
	tag, err := c.Load("tag", "team_id=$1 AND uuid=$2", c.P.TeamID, uuid)
	if err == nil && tag == nil {
		err = apiwrite.NotFound("Tag")
	}
	return tag, err
}

var errDuplicate = apiwrite.FailMessage(409, "Tag with this name already exists.")

func duplicate(err error) error {
	if apiwrite.IsUniqueViolation(err) {
		return errDuplicate
	}
	return err
}

func auditContext(c *apiwrite.Call, tag *apiwrite.Record) *apiwrite.Map {
	return apiwrite.M("team_id", c.P.TeamID, "tag_uuid", tag.UUID(), "tag_name", tag.Get("name"))
}

func serialize(tag *apiwrite.Record) *apiwrite.Map {
	return apiwrite.M("uuid", tag.UUID(), "name", tag.Get("name"), "created_at", tag.Get("created_at"), "updated_at", tag.Get("updated_at"))
}
