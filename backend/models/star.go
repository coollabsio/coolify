package models

import "time"

// Star is a row of stars.
type Star struct {
	ID            int64      `db:"id" json:"id"`
	UserID        int64      `db:"user_id" json:"user_id"`
	StarrableType string     `db:"starrable_type" json:"starrable_type"`
	StarrableID   int64      `db:"starrable_id" json:"starrable_id"`
	Position      int64      `db:"position" json:"position"`
	CreatedAt     *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt     *time.Time `db:"updated_at" json:"updated_at"`
}

func (Star) TableName() string  { return "stars" }
func (Star) RecordKind() string { return "star" }
