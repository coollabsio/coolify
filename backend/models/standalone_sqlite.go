package models

// StandaloneSqlite is a row of standalone_sqlites.
type StandaloneSqlite struct {
	DatabaseColumns
	SqliteDatabases     string  `db:"sqlite_databases" json:"sqlite_databases"`
	IsIncludeTimestamps bool    `db:"is_include_timestamps" json:"is_include_timestamps"`
	ConfigKey           *string `db:"config_key" json:"config_key"`
}

func (StandaloneSqlite) TableName() string  { return "standalone_sqlites" }
func (StandaloneSqlite) RecordKind() string { return "standalone_sqlite" }
func (StandaloneSqlite) softDeletes()       {}
