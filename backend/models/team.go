package models

import "time"

// Team is a row of teams.
type Team struct {
	ID                           int64      `db:"id" json:"id"`
	Name                         string     `db:"name" json:"name"`
	Description                  *string    `db:"description" json:"description"`
	PersonalTeam                 bool       `db:"personal_team" json:"personal_team"`
	CreatedAt                    *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                    *time.Time `db:"updated_at" json:"updated_at"`
	ShowBoarding                 bool       `db:"show_boarding" json:"show_boarding"`
	CustomServerLimit            *int64     `db:"custom_server_limit" json:"custom_server_limit"`
	IsMCPServerEnabled           bool       `db:"is_mcp_server_enabled" json:"is_mcp_server_enabled"`
	IsTerminalAPIEnabled         bool       `db:"is_terminal_api_enabled" json:"is_terminal_api_enabled"`
	IsBuildServerFallbackEnabled bool       `db:"is_build_server_fallback_enabled" json:"is_build_server_fallback_enabled"`
	AvatarPath                   *string    `db:"avatar_path" json:"avatar_path"`
	AvatarStorageType            *string    `db:"avatar_storage_type" json:"avatar_storage_type"`
	AvatarS3StorageID            *int64     `db:"avatar_s3_storage_id" json:"avatar_s3_storage_id"`
	IsTwoFactorRequired          bool       `db:"is_two_factor_required" json:"is_two_factor_required"`
	ScanImagesOnNewServers       bool       `db:"scan_images_on_new_servers" json:"scan_images_on_new_servers"`
}

func (Team) TableName() string  { return "teams" }
func (Team) RecordKind() string { return "team" }
