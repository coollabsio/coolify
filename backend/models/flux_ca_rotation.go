package models

import "time"

// FluxCaRotation is a row of flux_ca_rotations.
type FluxCaRotation struct {
	ID                         int64      `db:"id" json:"id"`
	UUID                       string     `db:"uuid" json:"uuid"`
	FromCertificateAuthorityID int64      `db:"from_certificate_authority_id" json:"from_certificate_authority_id"`
	ToCertificateAuthorityID   int64      `db:"to_certificate_authority_id" json:"to_certificate_authority_id"`
	Status                     string     `db:"status" json:"status"`
	DualBundleVersion          int64      `db:"dual_bundle_version" json:"dual_bundle_version"`
	FinalBundleVersion         *int64     `db:"final_bundle_version" json:"final_bundle_version"`
	SwitchForced               bool       `db:"switch_forced" json:"switch_forced"`
	CompletionForced           bool       `db:"completion_forced" json:"completion_forced"`
	LastError                  *string    `db:"last_error" json:"last_error"`
	StartedBy                  *int64     `db:"started_by" json:"started_by"`
	SwitchedAt                 *time.Time `db:"switched_at" json:"switched_at"`
	RetirementStartedAt        *time.Time `db:"retirement_started_at" json:"retirement_started_at"`
	CancelledAt                *time.Time `db:"cancelled_at" json:"cancelled_at"`
	CompletedAt                *time.Time `db:"completed_at" json:"completed_at"`
	CreatedAt                  *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                  *time.Time `db:"updated_at" json:"updated_at"`
}

func (FluxCaRotation) TableName() string  { return "flux_ca_rotations" }
func (FluxCaRotation) RecordKind() string { return "flux_ca_rotation" }
