package models

import "time"

// SslCertificate is a row of ssl_certificates.
type SslCertificate struct {
	ID                      int64      `db:"id" json:"id"`
	SSLCertificate          Secret     `db:"ssl_certificate" json:"-"`
	SSLPrivateKey           Secret     `db:"ssl_private_key" json:"-"`
	ConfigurationDir        *string    `db:"configuration_dir" json:"configuration_dir"`
	MountPath               *string    `db:"mount_path" json:"mount_path"`
	ResourceType            *string    `db:"resource_type" json:"resource_type"`
	ResourceID              *int64     `db:"resource_id" json:"resource_id"`
	ServerID                *int64     `db:"server_id" json:"server_id"`
	CommonName              string     `db:"common_name" json:"common_name"`
	SubjectAlternativeNames *JSON      `db:"subject_alternative_names" json:"subject_alternative_names"`
	ValidUntil              time.Time  `db:"valid_until" json:"valid_until"`
	IsCACertificate         bool       `db:"is_ca_certificate" json:"is_ca_certificate"`
	CreatedAt               *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt               *time.Time `db:"updated_at" json:"updated_at"`
	NodeClusterID           *int64     `db:"node_cluster_id" json:"node_cluster_id"`
}

func (SslCertificate) TableName() string  { return "ssl_certificates" }
func (SslCertificate) RecordKind() string { return "ssl_certificate" }
