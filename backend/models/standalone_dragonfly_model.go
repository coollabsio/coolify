package models

// StandaloneDragonfly is a row of standalone_dragonflies.
type StandaloneDragonfly struct {
	DatabaseColumns
	DragonflyPassword     Secret  `db:"dragonfly_password" json:"-"`
	IsIncludeTimestamps   bool    `db:"is_include_timestamps" json:"is_include_timestamps"`
	PublicPort            *int64  `db:"public_port" json:"public_port"`
	PortsMappings         *string `db:"ports_mappings" json:"ports_mappings"`
	EnableSSL             bool    `db:"enable_ssl" json:"enable_ssl"`
	PublicPortTimeout     *int64  `db:"public_port_timeout" json:"public_port_timeout"`
	LegacyPasswordQuoting bool    `db:"legacy_password_quoting" json:"-"`
	ConfigKey             *string `db:"config_key" json:"config_key"`
}

func (StandaloneDragonfly) TableName() string  { return "standalone_dragonflies" }
func (StandaloneDragonfly) RecordKind() string { return "standalone_dragonfly" }
func (StandaloneDragonfly) softDeletes()       {}
