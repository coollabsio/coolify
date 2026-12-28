package tags

import (
	"context"

	"app/internal/apiwrite"
	"app/models"
)

// List is the list of the tags of a team, for the routes of the tags and of the team.
func List(ctx context.Context, team int64) ([]*apiwrite.Map, error) {
	tags, err := models.ListOwned[models.Tag](ctx, team, "name,id", "true")
	result := []*apiwrite.Map{}
	for _, tag := range tags {
		result = append(result, serialize(tag))
	}
	return result, err
}
