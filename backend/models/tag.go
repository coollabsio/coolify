package models

import (
	"context"
	"time"

	"app/internal/apiwrite"
)

// Tag is a row of tags.
type Tag struct {
	ID        int64      `db:"id" json:"id"`
	UUID      string     `db:"uuid" json:"uuid"`
	Name      string     `db:"name" json:"name"`
	TeamID    *int64     `db:"team_id" json:"team_id"`
	CreatedAt *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt *time.Time `db:"updated_at" json:"updated_at"`
}

func (Tag) TableName() string  { return "tags" }
func (Tag) RecordKind() string { return "tag" }

// TagsOf are the tags of an application, a database or a service.
func TagsOf(ctx context.Context, resource *apiwrite.Record) ([]*Tag, error) {
	return List[Tag](ctx, "id", "id IN (SELECT tag_id FROM taggables WHERE taggable_type=$1 AND taggable_id=$2)", resource.Model.Class, resource.ID())
}
