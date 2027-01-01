package models

import "time"

// LocalPersistentVolume is a row of local_persistent_volumes.
type LocalPersistentVolume struct {
	ID                          int64      `db:"id" json:"id"`
	Name                        string     `db:"name" json:"name"`
	MountPath                   string     `db:"mount_path" json:"mount_path"`
	HostPath                    *string    `db:"host_path" json:"host_path"`
	ContainerID                 *string    `db:"container_id" json:"container_id"`
	ResourceType                *string    `db:"resource_type" json:"resource_type"`
	ResourceID                  *int64     `db:"resource_id" json:"resource_id"`
	CreatedAt                   *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                   *time.Time `db:"updated_at" json:"updated_at"`
	IsPreviewSuffixEnabled      bool       `db:"is_preview_suffix_enabled" json:"is_preview_suffix_enabled"`
	UUID                        string     `db:"uuid" json:"uuid"`
	StandaloneSqliteID          *int64     `db:"standalone_sqlite_id" json:"standalone_sqlite_id"`
	IgnoresComposeDriverOptions bool       `db:"ignores_compose_driver_options" json:"ignores_compose_driver_options"`
	IsExternal                  bool       `db:"is_external" json:"is_external"`
}

func (LocalPersistentVolume) TableName() string  { return "local_persistent_volumes" }
func (LocalPersistentVolume) RecordKind() string { return "local_persistent_volume" }
