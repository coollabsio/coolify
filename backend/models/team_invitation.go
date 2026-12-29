package models

import "time"

// TeamInvitation is a row of team_invitations.
type TeamInvitation struct {
	ID        int64      `db:"id" json:"id"`
	UUID      string     `db:"uuid" json:"uuid"`
	TeamID    int64      `db:"team_id" json:"team_id"`
	Email     string     `db:"email" json:"email"`
	Role      string     `db:"role" json:"role"`
	Link      Secret     `db:"link" json:"-"`
	Via       string     `db:"via" json:"via"`
	CreatedAt *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt *time.Time `db:"updated_at" json:"updated_at"`
	Access    *JSON      `db:"access" json:"access"`
}

func (TeamInvitation) TableName() string  { return "team_invitations" }
func (TeamInvitation) RecordKind() string { return "team_invitation" }
