package dns

import (
	"context"
	"net/netip"
	"time"

	"app/internal/apiwrite"
)

// ForgetResources is ManagedDnsRecordCleanup::forgetResources(). It stops
// tracking the records that only these resources use. The records stay at the
// provider, because another instance uses them.
func (m *Manager) ForgetResources(resources []*apiwrite.Record) error {
	keys := keysOf(resources)
	for _, resource := range resources {
		if resource.Model.Type != "application" {
			continue
		}
		previews, err := m.u.ListTrashed("application_preview", "id", "application_id=$1", resource.ID())
		if err != nil {
			return err
		}
		keys = append(keys, keysOf(previews)...)
	}
	records, err := m.referencing(keys, "true")
	if err != nil {
		return err
	}
	for _, record := range records {
		if err := m.deleteReferences(record, keys); err != nil {
			return err
		}
		used, err := m.u.Exists("managed_dns_record_references WHERE managed_dns_record_id=$1", record.ID())
		if err != nil {
			return err
		}
		if !used {
			if err := m.forget(record, "The resource was transferred to another Coolify instance, which uses the record now.", "info"); err != nil {
				return err
			}
		}
	}
	return nil
}

// Lookup asks one DNS server for the IPv4 and IPv6 addresses of a host.
func Lookup(ctx context.Context, server, host string, timeout time.Duration) ([]netip.Addr, error) {
	all := []netip.Addr{}
	for _, ipv6 := range []bool{false, true} {
		addresses, err := queryServer(ctx, server, host, ipv6, timeout)
		if err != nil {
			return nil, err
		}
		all = append(all, addresses...)
	}
	return all, nil
}
