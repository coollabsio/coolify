package models

// StandaloneClickhouse is a row of standalone_clickhouses.
type StandaloneClickhouse struct {
	DatabaseColumns
	ClickHouseAdminUser     string  `db:"clickhouse_admin_user" json:"clickhouse_admin_user"`
	ClickHouseAdminPassword Secret  `db:"clickhouse_admin_password" json:"-"`
	IsIncludeTimestamps     bool    `db:"is_include_timestamps" json:"is_include_timestamps"`
	PublicPort              *int64  `db:"public_port" json:"public_port"`
	PortsMappings           *string `db:"ports_mappings" json:"ports_mappings"`
	ClickHouseDB            string  `db:"clickhouse_db" json:"clickhouse_db"`
	PublicPortTimeout       *int64  `db:"public_port_timeout" json:"public_port_timeout"`
	ConfigKey               *string `db:"config_key" json:"config_key"`
}

func (StandaloneClickhouse) TableName() string  { return "standalone_clickhouses" }
func (StandaloneClickhouse) RecordKind() string { return "standalone_clickhouse" }
func (StandaloneClickhouse) softDeletes()       {}
