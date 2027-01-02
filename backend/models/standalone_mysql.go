package models

// StandaloneMysql is a row of standalone_mysqls.
type StandaloneMysql struct {
	DatabaseColumns
	MysqlRootPassword   Secret  `db:"mysql_root_password" json:"-"`
	MysqlUser           string  `db:"mysql_user" json:"mysql_user"`
	MysqlPassword       Secret  `db:"mysql_password" json:"-"`
	MysqlDatabase       string  `db:"mysql_database" json:"mysql_database"`
	MysqlConf           *string `db:"mysql_conf" json:"-"`
	PublicPort          *int64  `db:"public_port" json:"public_port"`
	PortsMappings       *string `db:"ports_mappings" json:"ports_mappings"`
	IsIncludeTimestamps bool    `db:"is_include_timestamps" json:"is_include_timestamps"`
	EnableSSL           bool    `db:"enable_ssl" json:"enable_ssl"`
	SSLMode             string  `db:"ssl_mode" json:"ssl_mode"`
	PublicPortTimeout   *int64  `db:"public_port_timeout" json:"public_port_timeout"`
	ConfigKey           *string `db:"config_key" json:"config_key"`
}

func (StandaloneMysql) TableName() string  { return "standalone_mysqls" }
func (StandaloneMysql) RecordKind() string { return "standalone_mysql" }
func (StandaloneMysql) softDeletes()       {}
