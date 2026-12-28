package models

// ServiceDatabase is a row of service_databases.
type ServiceDatabase struct {
	ServicePartColumns
	ServiceID         *int64  `db:"service_id" json:"service_id"`
	PublicPort        *int64  `db:"public_port" json:"public_port"`
	IsPublic          bool    `db:"is_public" json:"is_public"`
	CustomType        *string `db:"custom_type" json:"custom_type"`
	PublicPortTimeout *int64  `db:"public_port_timeout" json:"public_port_timeout"`
	ApplicationID     *int64  `db:"application_id" json:"application_id"`
}

func (ServiceDatabase) TableName() string  { return "service_databases" }
func (ServiceDatabase) RecordKind() string { return "service_database" }
func (ServiceDatabase) softDeletes()       {}
