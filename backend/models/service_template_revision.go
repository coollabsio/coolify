package models

import "time"

// ServiceTemplateRevision is a row of service_template_revisions.
type ServiceTemplateRevision struct {
	ID                    int64      `db:"id" json:"id"`
	ServiceID             int64      `db:"service_id" json:"service_id"`
	DockerComposeRaw      string     `db:"docker_compose_raw" json:"-"`
	TemplateReferenceHash *string    `db:"template_reference_hash" json:"template_reference_hash"`
	CreatedAt             *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt             *time.Time `db:"updated_at" json:"updated_at"`
}

func (ServiceTemplateRevision) TableName() string  { return "service_template_revisions" }
func (ServiceTemplateRevision) RecordKind() string { return "service_template_revision" }
