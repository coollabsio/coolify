package models

import "time"

// ProxyConfigurationVersion is a row of proxy_configuration_versions.
type ProxyConfigurationVersion struct {
	ID            int64      `db:"id" json:"id"`
	UUID          string     `db:"uuid" json:"uuid"`
	ServerID      int64      `db:"server_id" json:"server_id"`
	Configuration Secret     `db:"configuration" json:"-"`
	Hash          string     `db:"hash" json:"hash"`
	Source        string     `db:"source" json:"source"`
	UserID        *int64     `db:"user_id" json:"user_id"`
	AppliedAt     *time.Time `db:"applied_at" json:"applied_at"`
	CreatedAt     *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt     *time.Time `db:"updated_at" json:"updated_at"`
}

func (ProxyConfigurationVersion) TableName() string  { return "proxy_configuration_versions" }
func (ProxyConfigurationVersion) RecordKind() string { return "proxy_configuration_version" }
