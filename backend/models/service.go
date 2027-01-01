package models

import "time"

// Service is a row of services.
type Service struct {
	ID                             int64      `db:"id" json:"id"`
	UUID                           string     `db:"uuid" json:"uuid"`
	Name                           string     `db:"name" json:"name"`
	EnvironmentID                  int64      `db:"environment_id" json:"environment_id"`
	CreatedAt                      *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                      *time.Time `db:"updated_at" json:"updated_at"`
	ServerID                       *int64     `db:"server_id" json:"server_id"`
	Description                    *string    `db:"description" json:"description"`
	DockerComposeRaw               string     `db:"docker_compose_raw" json:"-"`
	DockerCompose                  *string    `db:"docker_compose" json:"-"`
	DestinationType                *string    `db:"destination_type" json:"destination_type"`
	DestinationID                  *int64     `db:"destination_id" json:"destination_id"`
	DeletedAt                      *time.Time `db:"deleted_at" json:"deleted_at"`
	ConnectToDockerNetwork         bool       `db:"connect_to_docker_network" json:"connect_to_docker_network"`
	ConfigHash                     *string    `db:"config_hash" json:"config_hash"`
	ServiceType                    *string    `db:"service_type" json:"service_type"`
	IsContainerLabelEscapeEnabled  bool       `db:"is_container_label_escape_enabled" json:"is_container_label_escape_enabled"`
	ComposeParsingVersion          string     `db:"compose_parsing_version" json:"compose_parsing_version"`
	TemplateReferenceHash          *string    `db:"template_reference_hash" json:"template_reference_hash"`
	TemplateDismissedHash          *string    `db:"template_dismissed_hash" json:"template_dismissed_hash"`
	RedactAllEnvValuesInLogs       bool       `db:"redact_all_env_values_in_logs" json:"redact_all_env_values_in_logs"`
	IsMaintenanceEnabled           bool       `db:"is_maintenance_enabled" json:"is_maintenance_enabled"`
	MaintenancePage                *string    `db:"maintenance_page" json:"maintenance_page"`
	IncludeCoolifyDefaultVariables bool       `db:"include_coolify_default_variables" json:"include_coolify_default_variables"`
	ConfigKey                      *string    `db:"config_key" json:"config_key"`
	ConfigMeta                     *JSON      `db:"config_meta" json:"config_meta"`
}

func (Service) TableName() string  { return "services" }
func (Service) RecordKind() string { return "service" }
func (Service) softDeletes()       {}
