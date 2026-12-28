package models

// StandaloneMariadb is a row of standalone_mariadbs.
type StandaloneMariadb struct {
	DatabaseColumns
	MariadbRootPassword Secret  `db:"mariadb_root_password" json:"-"`
	MariadbUser         string  `db:"mariadb_user" json:"mariadb_user"`
	MariadbPassword     Secret  `db:"mariadb_password" json:"-"`
	MariadbDatabase     string  `db:"mariadb_database" json:"mariadb_database"`
	MariadbConf         *string `db:"mariadb_conf" json:"-"`
	PublicPort          *int64  `db:"public_port" json:"public_port"`
	PortsMappings       *string `db:"ports_mappings" json:"ports_mappings"`
	EnableSSL           bool    `db:"enable_ssl" json:"enable_ssl"`
	PublicPortTimeout   *int64  `db:"public_port_timeout" json:"public_port_timeout"`
	ConfigKey           *string `db:"config_key" json:"config_key"`
}

func (StandaloneMariadb) TableName() string  { return "standalone_mariadbs" }
func (StandaloneMariadb) RecordKind() string { return "standalone_mariadb" }
func (StandaloneMariadb) softDeletes()       {}
