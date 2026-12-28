package models

// StandaloneKeydb is a row of standalone_keydbs.
type StandaloneKeydb struct {
	DatabaseColumns
	KeydbPassword         Secret  `db:"keydb_password" json:"-"`
	KeydbConf             *string `db:"keydb_conf" json:"-"`
	IsIncludeTimestamps   bool    `db:"is_include_timestamps" json:"is_include_timestamps"`
	PublicPort            *int64  `db:"public_port" json:"public_port"`
	PortsMappings         *string `db:"ports_mappings" json:"ports_mappings"`
	EnableSSL             bool    `db:"enable_ssl" json:"enable_ssl"`
	PublicPortTimeout     *int64  `db:"public_port_timeout" json:"public_port_timeout"`
	LegacyPasswordQuoting bool    `db:"legacy_password_quoting" json:"-"`
	ConfigKey             *string `db:"config_key" json:"config_key"`
}

func (StandaloneKeydb) TableName() string  { return "standalone_keydbs" }
func (StandaloneKeydb) RecordKind() string { return "standalone_keydb" }
func (StandaloneKeydb) softDeletes()       {}
