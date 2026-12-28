package models

// StandaloneRedis is a row of standalone_redis.
type StandaloneRedis struct {
	DatabaseColumns
	RedisConf             *string `db:"redis_conf" json:"-"`
	PublicPort            *int64  `db:"public_port" json:"public_port"`
	PortsMappings         *string `db:"ports_mappings" json:"ports_mappings"`
	IsIncludeTimestamps   bool    `db:"is_include_timestamps" json:"is_include_timestamps"`
	EnableSSL             bool    `db:"enable_ssl" json:"enable_ssl"`
	PublicPortTimeout     *int64  `db:"public_port_timeout" json:"public_port_timeout"`
	LegacyPasswordQuoting bool    `db:"legacy_password_quoting" json:"-"`
	ConfigKey             *string `db:"config_key" json:"config_key"`
}

func (StandaloneRedis) TableName() string  { return "standalone_redis" }
func (StandaloneRedis) RecordKind() string { return "standalone_redis" }
func (StandaloneRedis) softDeletes()       {}
