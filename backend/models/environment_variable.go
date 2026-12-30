package models

import "time"

// EnvironmentVariable is a row of environment_variables.
type EnvironmentVariable struct {
	ID                    int64      `db:"id" json:"id"`
	Key                   string     `db:"key" json:"key"`
	Value                 *Secret    `db:"value" json:"-"`
	IsPreview             bool       `db:"is_preview" json:"is_preview"`
	CreatedAt             *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt             *time.Time `db:"updated_at" json:"updated_at"`
	IsShownOnce           bool       `db:"is_shown_once" json:"is_shown_once"`
	IsMultiline           bool       `db:"is_multiline" json:"is_multiline"`
	Version               string     `db:"version" json:"version"`
	IsLiteral             bool       `db:"is_literal" json:"is_literal"`
	UUID                  string     `db:"uuid" json:"uuid"`
	Order                 *int64     `db:"order" json:"order"`
	IsRequired            bool       `db:"is_required" json:"is_required"`
	IsShared              bool       `db:"is_shared" json:"is_shared"`
	ResourceableType      *string    `db:"resourceable_type" json:"resourceable_type"`
	ResourceableID        *int64     `db:"resourceable_id" json:"resourceable_id"`
	IsRuntime             bool       `db:"is_runtime" json:"is_runtime"`
	IsBuildtime           bool       `db:"is_buildtime" json:"is_buildtime"`
	Comment               *string    `db:"comment" json:"comment"`
	UsesLegacyEscaping    bool       `db:"uses_legacy_escaping" json:"-"`
	PreserveComposeNull   bool       `db:"preserve_compose_null" json:"preserve_compose_null"`
	IsProductionValueCopy bool       `db:"is_production_value_copy" json:"is_production_value_copy"`
	ConfigMeta            *JSON      `db:"config_meta" json:"config_meta"`
	ComposeServices       *JSON      `db:"compose_services" json:"compose_services"`
	IsFileSecret          bool       `db:"is_file_secret" json:"is_file_secret"`
	SecretFileUID         *int64     `db:"secret_file_uid" json:"secret_file_uid"`
	SecretFileGID         *int64     `db:"secret_file_gid" json:"secret_file_gid"`
	SecretFileMode        *string    `db:"secret_file_mode" json:"secret_file_mode"`
}

func (EnvironmentVariable) TableName() string  { return "environment_variables" }
func (EnvironmentVariable) RecordKind() string { return "environment_variable" }
