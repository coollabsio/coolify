// Package tags attaches the tags of a team to its applications, databases and services.
package tags

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

// Scope is one set of alternative grants. A resource must match every scope.
type Scope struct {
	Projects, Environments, Resources []string
}

// Visible returns all selectable tags, or only those with the requested names.
func Visible(ctx context.Context, team int64, scopes []Scope, names []string) ([]*models.Tag, error) {
	condition := sqltext.SQL("true")
	var args []any
	if len(scopes) > 0 {
		var filters []sqltext.SQL
		for _, scope := range scopes {
			n := len(args) + 2
			filters = append(filters, "(p.uuid=ANY("+sqltext.Param(n)+") OR e.uuid=ANY("+sqltext.Param(n+1)+") OR r.uuid=ANY("+sqltext.Param(n+2)+"))")
			args = append(args, scope.Projects, scope.Environments, scope.Resources)
		}
		var tagged []sqltext.SQL
		for _, name := range append([]string{"application", "service"}, apiwrite.Databases...) {
			kind := apiwrite.ModelOf(name)
			tagged = append(tagged, `SELECT t.tag_id FROM taggables t JOIN `+sqltext.Name(kind.Table)+` r ON r.id=t.taggable_id JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE t.taggable_type=`+sqltext.Quote(kind.Class)+` AND p.team_id=$1 AND r.deleted_at IS NULL AND `+sqltext.Join(filters, " AND "))
		}
		condition = "id IN (" + sqltext.Join(tagged, " UNION ALL ") + ")"
	}
	if names != nil {
		condition += " AND name=ANY(" + sqltext.Param(len(args)+2) + ")"
		args = append(args, names)
	}
	return models.ListOwned[models.Tag](ctx, team, "name", condition, args...)
}

// authorized finds the tags that the user can see. A name without one needs the permission to create a tag.
func authorized(c *apiwrite.Call, names []string, field string) ([]*models.Tag, error) {
	scopes := make([]Scope, len(c.P.Layers))
	for i, layer := range c.P.Layers {
		scope := &scopes[i]
		for _, g := range layer {
			switch {
			case g.Resource != "":
				scope.Resources = append(scope.Resources, g.Resource)
			case g.Environment != "":
				scope.Environments = append(scope.Environments, g.Environment)
			case g.Project != "":
				scope.Projects = append(scope.Projects, g.Project)
			}
		}
	}
	existing, err := Visible(c.Ctx, c.P.TeamID, scopes, names)
	if err != nil || len(existing) == len(names) {
		return existing, err
	}
	// An older tag can have a name that a new tag cannot have.
	for _, name := range names {
		if slices.ContainsFunc(existing, func(tag *models.Tag) bool { return tag.Name == name }) {
			continue
		}
		if reason := InvalidName(name); reason != "" {
			return nil, apiwrite.InvalidField(field, reason)
		}
	}
	return existing, c.AuthorizeTeam("write", "")
}

// Create returns the winning row and whether this request created it.
// The caller must have team-wide write access.
func Create(u *apiwrite.Unit, team int64, name string) (*models.Tag, bool, error) {
	var tag *models.Tag
	err := u.AsSavepoint(func() error {
		return u.Savepoint(func() (err error) {
			tag, err = models.Create[models.Tag](u.Ctx, apiwrite.M("name", name, "team_id", team))
			return err
		})
	})
	if apiwrite.IsUniqueViolation(err) {
		existing, lookupErr := models.LoadOwned[models.Tag](u.Ctx, team, "name=$2", name)
		if lookupErr != nil || existing != nil {
			return existing, false, lookupErr
		}
	}
	return tag, err == nil, err
}

// Attach reports whether this request added the link.
func Attach(u *apiwrite.Unit, resource *apiwrite.Record, id int64) (bool, error) {
	result, err := u.Tx.ExecContext(u.Ctx, "INSERT INTO taggables(tag_id,taggable_id,taggable_type) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", id, resource.ID(), resource.Model.Class)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// AttachNames checks the complete batch before it changes any links.
func AttachNames(c *apiwrite.Call, resource *apiwrite.Resource, names []string) error {
	existing, err := authorized(c, names, "tag_name")
	if err != nil {
		return err
	}
	for _, name := range names {
		i := slices.IndexFunc(existing, func(tag *models.Tag) bool { return tag.Name == name })
		var tag *models.Tag
		if i >= 0 {
			tag = existing[i]
		} else {
			tag, _, err = Create(c.Unit, c.P.TeamID, name)
			if err != nil {
				return err
			}
		}
		if _, err := Attach(c.Unit, resource.Record, tag.ID); err != nil {
			return err
		}
	}
	return nil
}

// InvalidName checks a normalized tag name.
func InvalidName(name string) string {
	switch {
	case utf8.RuneCountInString(name) < 2:
		return "Each tag name must be at least 2 characters after sanitization."
	case utf8.RuneCountInString(name) > 255:
		return "A tag name cannot exceed 255 characters."
	case strings.ContainsFunc(name, unicode.IsSpace):
		return "A tag name cannot contain spaces."
	}
	return ""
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
	_, err := authorized(c, names, "tags")
	return names, err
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
		if name := Sanitize(item); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// Sanitize removes HTML and outer spaces, and makes the name lowercase. InvalidName checks the result.
func Sanitize(name any) string {
	return phpvalue.ASCIILower(phpvalue.Trim(apiwrite.StripTags(apiwrite.String(name))))
}
