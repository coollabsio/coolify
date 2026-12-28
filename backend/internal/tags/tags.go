// Package tags attaches the tags of a team to its applications, databases and services.
package tags

import (
	"database/sql"
	"slices"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"

	"go.laravel.com/db"
)

// AttachNames is authorizeNewTags() and then attachTagsToResource(). The routes
// that create a resource with a "tags" field use it too.
func AttachNames(c *apiwrite.Call, resource *apiwrite.Resource, names []string) error {
	existing, err := models.List[models.Tag](c.Ctx, "id", "team_id=$1 AND name=ANY($2)", c.P.TeamID, names)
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
				tag, err = models.Load[models.Tag](c.Ctx, "team_id=$1 AND name=$2", c.P.TeamID, name)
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

// Missing reports that the team has not all of the tags, so that the request would create one.
func Missing(c *apiwrite.Call, names []string) (bool, error) {
	found, err := models.Count[models.Tag](c.Ctx, "team_id=$1 AND name=ANY($2)", c.P.TeamID, names)
	return found < len(names), err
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
	return apiwrite.Lower(phpvalue.Trim(apiwrite.StripTags(apiwrite.String(name))))
}
