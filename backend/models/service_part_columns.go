package models

import "time"

// ServicePartColumns are the columns that the applications and databases of a service share.
type ServicePartColumns struct {
	ID                   int64      `db:"id" json:"id"`
	UUID                 string     `db:"uuid" json:"uuid"`
	Name                 string     `db:"name" json:"name"`
	HumanName            *string    `db:"human_name" json:"human_name"`
	Description          *string    `db:"description" json:"description"`
	Ports                *string    `db:"ports" json:"ports"`
	Exposes              *string    `db:"exposes" json:"exposes"`
	Status               string     `db:"status" json:"status"`
	CreatedAt            *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt            *time.Time `db:"updated_at" json:"updated_at"`
	ExcludeFromStatus    bool       `db:"exclude_from_status" json:"exclude_from_status"`
	Image                *string    `db:"image" json:"image"`
	IsLogDrainEnabled    bool       `db:"is_log_drain_enabled" json:"is_log_drain_enabled"`
	IsIncludeTimestamps  bool       `db:"is_include_timestamps" json:"is_include_timestamps"`
	DeletedAt            *time.Time `db:"deleted_at" json:"deleted_at"`
	IsGzipEnabled        bool       `db:"is_gzip_enabled" json:"is_gzip_enabled"`
	IsStripprefixEnabled bool       `db:"is_stripprefix_enabled" json:"is_stripprefix_enabled"`
	LastOnlineAt         time.Time  `db:"last_online_at" json:"last_online_at"`
	IsMigrated           bool       `db:"is_migrated" json:"is_migrated"`
	IsRemovedFromCompose bool       `db:"is_removed_from_compose" json:"is_removed_from_compose"`
}
