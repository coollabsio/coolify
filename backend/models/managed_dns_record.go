package models

import "time"

// ManagedDnsRecord is a row of managed_dns_records.
type ManagedDnsRecord struct {
	ID                 int64      `db:"id" json:"id"`
	UUID               string     `db:"uuid" json:"uuid"`
	TeamID             int64      `db:"team_id" json:"team_id"`
	IntegrationTokenID int64      `db:"integration_token_id" json:"integration_token_id"`
	DNSProviderZoneID  int64      `db:"dns_provider_zone_id" json:"dns_provider_zone_id"`
	ProviderRecordID   string     `db:"provider_record_id" json:"provider_record_id"`
	Type               string     `db:"type" json:"type"`
	Name               string     `db:"name" json:"name"`
	Content            string     `db:"content" json:"content"`
	CreatedAt          *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt          *time.Time `db:"updated_at" json:"updated_at"`
	Owned              bool       `db:"owned" json:"owned"`
}

func (ManagedDnsRecord) TableName() string  { return "managed_dns_records" }
func (ManagedDnsRecord) RecordKind() string { return "managed_dns_record" }
