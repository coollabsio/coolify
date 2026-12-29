package models

import "time"

// ImageScanPolicy is a row of image_scan_policies.
type ImageScanPolicy struct {
	ID          int64      `db:"id" json:"id"`
	UUID        string     `db:"uuid" json:"uuid"`
	ScopeType   *string    `db:"scope_type" json:"scope_type"`
	ScopeID     *int64     `db:"scope_id" json:"scope_id"`
	GateMode    *string    `db:"gate_mode" json:"gate_mode"`
	OnScanError *string    `db:"on_scan_error" json:"on_scan_error"`
	CountMedium *bool      `db:"count_medium" json:"count_medium"`
	CreatedAt   *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt   *time.Time `db:"updated_at" json:"updated_at"`
}

func (ImageScanPolicy) TableName() string  { return "image_scan_policies" }
func (ImageScanPolicy) RecordKind() string { return "image_scan_policy" }
