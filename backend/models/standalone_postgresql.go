package models

// StandalonePostgresql is a row of standalone_postgresqls.
type StandalonePostgresql struct {
	DatabaseColumns
	PostgresUser           string  `db:"postgres_user" json:"postgres_user"`
	PostgresPassword       Secret  `db:"postgres_password" json:"-"`
	PostgresDB             string  `db:"postgres_db" json:"postgres_db"`
	PostgresInitdbArgs     *string `db:"postgres_initdb_args" json:"postgres_initdb_args"`
	PostgresHostAuthMethod *string `db:"postgres_host_auth_method" json:"postgres_host_auth_method"`
	InitScripts            *JSON   `db:"init_scripts" json:"-"`
	PublicPort             *int64  `db:"public_port" json:"public_port"`
	PortsMappings          *string `db:"ports_mappings" json:"ports_mappings"`
	PostgresConf           *string `db:"postgres_conf" json:"-"`
	IsIncludeTimestamps    bool    `db:"is_include_timestamps" json:"is_include_timestamps"`
	EnableSSL              bool    `db:"enable_ssl" json:"enable_ssl"`
	SSLMode                string  `db:"ssl_mode" json:"ssl_mode"`
	PublicPortTimeout      *int64  `db:"public_port_timeout" json:"public_port_timeout"`
	ConfigKey              *string `db:"config_key" json:"config_key"`
}

func (StandalonePostgresql) TableName() string  { return "standalone_postgresqls" }
func (StandalonePostgresql) RecordKind() string { return "standalone_postgresql" }
func (StandalonePostgresql) softDeletes()       {}
