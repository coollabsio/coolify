package models

import "time"

// DnsProviderZone is a row of dns_provider_zones.
type DnsProviderZone struct {
	ID                 int64      `db:"id" json:"id"`
	UUID               string     `db:"uuid" json:"uuid"`
	IntegrationTokenID int64      `db:"integration_token_id" json:"integration_token_id"`
	ProviderZoneID     string     `db:"provider_zone_id" json:"provider_zone_id"`
	Name               string     `db:"name" json:"name"`
	AccountID          *string    `db:"account_id" json:"account_id"`
	AccountName        *string    `db:"account_name" json:"account_name"`
	CreatedAt          *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt          *time.Time `db:"updated_at" json:"updated_at"`
}

func (DnsProviderZone) TableName() string  { return "dns_provider_zones" }
func (DnsProviderZone) RecordKind() string { return "dns_provider_zone" }
