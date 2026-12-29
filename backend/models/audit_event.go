package models

import "time"

// AuditEvent is a row of audit_events.
type AuditEvent struct {
	ID             int64     `db:"id" json:"id"`
	TeamID         *int64    `db:"team_id" json:"team_id"`
	Event          string    `db:"event" json:"event"`
	Source         string    `db:"source" json:"source"`
	Action         string    `db:"action" json:"action"`
	ActorType      string    `db:"actor_type" json:"actor_type"`
	ActorID        *int64    `db:"actor_id" json:"actor_id"`
	ActorName      *string   `db:"actor_name" json:"actor_name"`
	ActorEmail     *string   `db:"actor_email" json:"actor_email"`
	ActorTokenID   *int64    `db:"actor_token_id" json:"actor_token_id"`
	ActorTokenName *string   `db:"actor_token_name" json:"actor_token_name"`
	ResourceType   *string   `db:"resource_type" json:"resource_type"`
	ResourceUUID   *string   `db:"resource_uuid" json:"resource_uuid"`
	ResourceName   *string   `db:"resource_name" json:"resource_name"`
	Description    string    `db:"description" json:"description"`
	Metadata       *JSON     `db:"metadata" json:"metadata"`
	IPAddress      *string   `db:"ip_address" json:"ip_address"`
	UserAgent      *string   `db:"user_agent" json:"user_agent"`
	CreatedAt      time.Time `db:"created_at" json:"created_at"`
	Changes        *Secret   `db:"changes" json:"-"`
	Level          string    `db:"level" json:"level"`
}

func (AuditEvent) TableName() string  { return "audit_events" }
func (AuditEvent) RecordKind() string { return "audit_event" }
