package models

import "time"

// UserChangelogRead is a row of user_changelog_reads.
type UserChangelogRead struct {
	ID         int64      `db:"id" json:"id"`
	UserID     int64      `db:"user_id" json:"user_id"`
	ReleaseTag string     `db:"release_tag" json:"release_tag"`
	ReadAt     time.Time  `db:"read_at" json:"read_at"`
	CreatedAt  *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt  *time.Time `db:"updated_at" json:"updated_at"`
}

func (UserChangelogRead) TableName() string  { return "user_changelog_reads" }
func (UserChangelogRead) RecordKind() string { return "user_changelog_read" }
