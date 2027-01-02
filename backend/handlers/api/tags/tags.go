// Package tags serves the tags of a team and of its applications, databases and services. It ports
// TagsController and HandlesTagsApi, and is the reference area for writes with a typed model.
package tags

import (
	"slices"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/tags"
	"app/models"
)

func Create(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeTeam("write", ""); err != nil {
		return nil, err
	}
	name, err := tagName(c)
	if err != nil {
		return nil, err
	}
	taken, err := models.ExistsOwned[models.Tag](c.Ctx, c.P.TeamID, "name=$2", name)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, errDuplicate
	}
	tag, err := models.Create[models.Tag](c.Ctx, apiwrite.M("name", name, "team_id", c.P.TeamID))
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
	taken, err := models.ExistsOwned[models.Tag](c.Ctx, c.P.TeamID, "name=$2 AND id<>$3", name, tag.ID)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, errDuplicate
	}
	if err := models.Update(c.Ctx, tag, apiwrite.M("name", name)); err != nil {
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
	if err := models.Delete(c.Ctx, tag); err != nil {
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
		names := tags.Normalize(in.Get("tag_names"), in.Get("tag_name"))
		if slices.ContainsFunc(names, tooShort) {
			return nil, apiwrite.InvalidField("tag_name", "Each tag name must be at least 2 characters after sanitization.")
		}
		if err := tags.AttachNames(c, resource, names); err != nil {
			return nil, err
		}
		tags, err := models.TagsOf(c.Ctx, resource.Record)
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
		result, err := c.Tx.ExecContext(c.Ctx, "DELETE FROM taggables WHERE tag_id=$1 AND taggable_id=$2 AND taggable_type=$3", tag.ID, resource.ID(), resource.Model.Class)
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return nil, apiwrite.FailMessage(404, "Tag not found on resource.")
		}
		return apiwrite.Message(200, "Tag removed.")
	}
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
	name := tags.Sanitize(in.Get("name"))
	if tooShort(name) {
		return "", apiwrite.InvalidField("name", "The tag name must be at least 2 characters after sanitization.")
	}
	if reason := tags.InvalidName(name); reason != "" {
		return "", apiwrite.InvalidField("name", reason)
	}
	return name, nil
}

func find(c *apiwrite.Call, uuid string) (*models.Tag, error) {
	tag, err := models.LoadOwned[models.Tag](c.Ctx, c.P.TeamID, "uuid=$2", uuid)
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

func auditContext(c *apiwrite.Call, tag *models.Tag) *apiwrite.Map {
	return apiwrite.M("team_id", c.P.TeamID, "tag_uuid", tag.UUID, "tag_name", tag.Name)
}

func serialize(tag *models.Tag) *apiwrite.Map {
	return apiwrite.M("uuid", tag.UUID, "name", tag.Name, "created_at", models.JSONTime(tag.CreatedAt), "updated_at", models.JSONTime(tag.UpdatedAt))
}
