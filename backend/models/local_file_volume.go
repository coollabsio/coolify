package models

import "time"

// LocalFileVolume is a row of local_file_volumes.
type LocalFileVolume struct {
	ID                     int64      `db:"id" json:"id"`
	UUID                   string     `db:"uuid" json:"uuid"`
	FsPath                 string     `db:"fs_path" json:"fs_path"`
	MountPath              *string    `db:"mount_path" json:"mount_path"`
	Content                *Secret    `db:"content" json:"-"`
	ResourceType           *string    `db:"resource_type" json:"resource_type"`
	ResourceID             *int64     `db:"resource_id" json:"resource_id"`
	CreatedAt              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt              *time.Time `db:"updated_at" json:"updated_at"`
	IsDirectory            bool       `db:"is_directory" json:"is_directory"`
	Chown                  *string    `db:"chown" json:"chown"`
	Chmod                  *string    `db:"chmod" json:"chmod"`
	IsBasedOnGit           bool       `db:"is_based_on_git" json:"is_based_on_git"`
	IsPreviewSuffixEnabled bool       `db:"is_preview_suffix_enabled" json:"is_preview_suffix_enabled"`
	IsHostFile             bool       `db:"is_host_file" json:"is_host_file"`
	FsPathHash             string     `db:"fs_path_hash" json:"fs_path_hash"`
	PendingInitialization  bool       `db:"pending_initialization" json:"pending_initialization"`
	VariableFsPath         *string    `db:"variable_fs_path" json:"variable_fs_path"`
	ComposeStatus          *string    `db:"compose_status" json:"compose_status"`
}

func (LocalFileVolume) TableName() string  { return "local_file_volumes" }
func (LocalFileVolume) RecordKind() string { return "local_file_volume" }
