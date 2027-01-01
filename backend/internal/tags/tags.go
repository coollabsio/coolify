// Package tags attaches the tags of a team to its applications, databases and services.
package tags

import (
	"database/sql"
	"errors"
	"slices"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"

	"go.laravel.com/db"
)

// AttachNames is authorizeNewTags() and then attachTagsToResource(). The routes
// that create a resource with a "tags" field use it too.
func AttachNames(c *apiwrite.Call, resource *apiwrite.Resource, names []string) error {
	existing, err := models.ListOwned[models.Tag](c.Ctx, c.P.TeamID, "id", "name=ANY($2)", names)
	if err != nil {
		return err
	}
	if len(existing) < len(names) {
		if err := c.AuthorizeTeam("write", ""); err != nil {
			return err
		}
	}
	for _, name := range names {
		i := slices.IndexFunc(existing, func(tag *models.Tag) bool { return tag.Name == name })
		var tag *models.Tag
		if i >= 0 {
			tag = existing[i]
		} else {
			// createOrFirst(): another request can create the tag first.
			err := c.AsSavepoint(func() (err error) {
				tag, err = models.Create[models.Tag](c.Ctx, apiwrite.M("name", name, "team_id", c.P.TeamID))
				return err
			})
			if db.IsUniqueViolation(err) {
				tag, err = models.LoadOwned[models.Tag](c.Ctx, c.P.TeamID, "name=$2", name)
			}
			if err == nil && tag == nil {
				err = sql.ErrNoRows
			}
			if err != nil {
				return err
			}
		}
		if _, err := c.Tx.ExecContext(c.Ctx, "INSERT INTO taggables(tag_id,taggable_id,taggable_type) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", tag.ID, resource.ID(), resource.Model.Class); err != nil {
			return err
		}
	}
	return nil
}

// Names is validateTagsParameter().
func Names(c *apiwrite.Call, in apiwrite.Input) ([]string, error) {
	if !in.Has("tags") {
		return nil, nil
	}
	if in.Get("tags") == nil {
		return nil, errors.New("PHP cannot normalize null tags")
	}
	names := Normalize(in.Get("tags"), nil)
	if slices.ContainsFunc(names, func(name string) bool { return utf8.RuneCountInString(name) < 2 }) {
		return nil, apiwrite.InvalidField("tags", "Each tag name must be at least 2 characters after sanitization.")
	}
	found, err := models.CountOwned[models.Tag](c.Ctx, c.P.TeamID, "name=ANY($2)", names)
	if err != nil {
		return nil, err
	}
	if found < len(names) {
		// The request creates a tag.
		if err := c.AuthorizeTeam("write", ""); err != nil {
			return nil, err
		}
	}
	return names, nil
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
		if name := NormalizeName(item); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func NormalizeName(name any) string {
	return phpvalue.ASCIILower(phpvalue.Trim(apiwrite.StripTags(apiwrite.String(name))))
}
