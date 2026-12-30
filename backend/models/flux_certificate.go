package models

import "time"

// FluxCertificate is a row of flux_certificates.
type FluxCertificate struct {
	ID                     int64      `db:"id" json:"id"`
	UUID                   string     `db:"uuid" json:"uuid"`
	CertificateAuthorityID int64      `db:"certificate_authority_id" json:"certificate_authority_id"`
	Version                int64      `db:"version" json:"version"`
	CertificatePEM         string     `db:"certificate_pem" json:"certificate_pem"`
	PrivateKeyPEM          Secret     `db:"private_key_pem" json:"-"`
	Fingerprint            string     `db:"fingerprint" json:"fingerprint"`
	SerialNumber           string     `db:"serial_number" json:"serial_number"`
	Identities             JSON       `db:"identities" json:"identities"`
	ValidFrom              time.Time  `db:"valid_from" json:"valid_from"`
	ValidUntil             time.Time  `db:"valid_until" json:"valid_until"`
	State                  string     `db:"state" json:"state"`
	CreatedAt              *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt              *time.Time `db:"updated_at" json:"updated_at"`
}

func (FluxCertificate) TableName() string  { return "flux_certificates" }
func (FluxCertificate) RecordKind() string { return "flux_certificate" }
