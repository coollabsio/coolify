package dns

import "app/internal/apiwrite"

// OwnershipComment is $record->ownershipComment(). A transfer sends it with the
// record, so the next instance can prove that the record came from this one.
func OwnershipComment(record *apiwrite.Record) string { return ownershipComment(record.UUID()) }

// AddReference is $record->addReference($user).
func (m *Manager) AddReference(record, user *apiwrite.Record) error {
	return m.reference(record, []*apiwrite.Record{user})
}

// Adopt is DnsRecordManager::adoptRecord(): it replaces the ownership comment of the instance that sent the record.
// False means that the record has another comment or content at the provider now.
func (m *Manager) Adopt(record *apiwrite.Record, previous string) (adopted bool, err error) {
	z, err := m.zoneOf(record)
	if err != nil || z == nil {
		return false, err
	}
	err = m.locked(z.Token.Team, record.Text("name"), func() error {
		api, err := m.api(z.Token)
		if err == nil {
			adopted, err = m.adopt(z, api, record, previous)
		}
		return err
	})
	return adopted, err
}

// zoneOf is the zone of a record whose token can still change DNS records, or nil. It saves the rows written before.
func (m *Manager) zoneOf(record *apiwrite.Record) (*Zone, error) {
	if record.Raw("dns_provider_zone_id") == nil {
		return nil, nil
	}
	zones, err := m.loadZones("z.id=$1 AND t.provider IN ('cloudflare','hetzner','digitalocean')", record.Raw("dns_provider_zone_id"))
	if err != nil || len(zones) == 0 {
		return nil, err
	}
	return zones[0], m.u.Commit()
}

// adopt changes the comment of a record that still is as this instance knows it.
func (m *Manager) adopt(z *Zone, api provider, record *apiwrite.Record, previous string) (bool, error) {
	remote, err := api.find(z, record.Text("provider_record_id"))
	if err != nil || remote == nil {
		return false, err
	}
	if remote.Type != record.Text("type") || remote.Name != record.Text("name") || !SameAddress(remote.Content, record.Text("content")) || remote.Comment == nil || *remote.Comment != previous {
		return false, nil
	}
	if err := api.comment(z, *remote, ownershipComment(record.UUID())); err != nil {
		return false, err
	}
	return true, m.audit("ownership_adopted", z.Token, z.Name, record.Text("name"), nil)
}
