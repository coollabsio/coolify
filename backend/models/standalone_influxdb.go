package models

// StandaloneInfluxdb is a row of standalone_influxdbs.
type StandaloneInfluxdb struct {
	DatabaseColumns
	InfluxdbAdminUser     string  `db:"influxdb_admin_user" json:"influxdb_admin_user"`
	InfluxdbAdminPassword Secret  `db:"influxdb_admin_password" json:"-"`
	InfluxdbAdminToken    Secret  `db:"influxdb_admin_token" json:"-"`
	InfluxdbOrg           string  `db:"influxdb_org" json:"influxdb_org"`
	InfluxdbBucket        string  `db:"influxdb_bucket" json:"influxdb_bucket"`
	IsIncludeTimestamps   bool    `db:"is_include_timestamps" json:"is_include_timestamps"`
	PublicPort            *int64  `db:"public_port" json:"public_port"`
	PublicPortTimeout     *int64  `db:"public_port_timeout" json:"public_port_timeout"`
	PortsMappings         *string `db:"ports_mappings" json:"ports_mappings"`
}

func (StandaloneInfluxdb) TableName() string  { return "standalone_influxdbs" }
func (StandaloneInfluxdb) RecordKind() string { return "standalone_influxdb" }
func (StandaloneInfluxdb) softDeletes()       {}
