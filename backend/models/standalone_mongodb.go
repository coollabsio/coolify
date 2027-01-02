package models

// StandaloneMongodb is a row of standalone_mongodbs.
type StandaloneMongodb struct {
	DatabaseColumns
	MongoConf               *string `db:"mongo_conf" json:"-"`
	MongoInitdbRootUsername string  `db:"mongo_initdb_root_username" json:"mongo_initdb_root_username"`
	MongoInitdbRootPassword Secret  `db:"mongo_initdb_root_password" json:"-"`
	MongoInitdbDatabase     string  `db:"mongo_initdb_database" json:"mongo_initdb_database"`
	PublicPort              *int64  `db:"public_port" json:"public_port"`
	PortsMappings           *string `db:"ports_mappings" json:"ports_mappings"`
	IsIncludeTimestamps     bool    `db:"is_include_timestamps" json:"is_include_timestamps"`
	EnableSSL               bool    `db:"enable_ssl" json:"enable_ssl"`
	SSLMode                 string  `db:"ssl_mode" json:"ssl_mode"`
	PublicPortTimeout       *int64  `db:"public_port_timeout" json:"public_port_timeout"`
	ConfigKey               *string `db:"config_key" json:"config_key"`
}

func (StandaloneMongodb) TableName() string  { return "standalone_mongodbs" }
func (StandaloneMongodb) RecordKind() string { return "standalone_mongodb" }
func (StandaloneMongodb) softDeletes()       {}
