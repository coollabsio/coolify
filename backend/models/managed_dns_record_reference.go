package models

import "time"

// ManagedDnsRecordReference is a row of managed_dns_record_references.
type ManagedDnsRecordReference struct {
	ID                 int64      `db:"id" json:"id"`
	ManagedDNSRecordID int64      `db:"managed_dns_record_id" json:"managed_dns_record_id"`
	ResourceType       string     `db:"resource_type" json:"resource_type"`
	ResourceID         int64      `db:"resource_id" json:"resource_id"`
	CreatedAt          *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt          *time.Time `db:"updated_at" json:"updated_at"`
}

func (ManagedDnsRecordReference) TableName() string  { return "managed_dns_record_references" }
func (ManagedDnsRecordReference) RecordKind() string { return "managed_dns_record_reference" }
