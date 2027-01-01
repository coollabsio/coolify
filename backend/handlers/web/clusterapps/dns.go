package clusterapps

import (
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/nodedns"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// dnsSection is ClusterDomainDns::data() and ClusterDomainsSection::props() for the DNS records of the Domains page.
// pending is true when a hostname waits for the background sync, so the page polls.
func (p *page) dnsSection() (inertia.Props, bool, error) {
	data, err := nodedns.Status(p.unit, p.workload)
	if err != nil {
		return nil, false, err
	}
	addresses := []inertia.Props{}
	for _, address := range data.Addresses {
		addresses = append(addresses, inertia.P("type", recordType(address), "address", address))
	}
	rows := []inertia.Props{}
	pending := false
	for _, row := range data.Rows {
		if row.Status == "Pending" {
			pending = true
		}
		zones := []inertia.Props{}
		for _, zone := range row.Zones {
			zones = append(zones, inertia.P("id", zone.ID, "zone", zone.Zone, "credential", zone.Credential, "automatic", zone.Automatic))
		}
		records := []inertia.Props{}
		for _, record := range row.Records {
			records = append(records, inertia.P("type", record.Type, "content", record.Content, "owned", record.Owned))
		}
		var provider any
		if row.DNS.Provider != nil {
			provider = *row.DNS.Provider
		}
		rows = append(rows, inertia.P(
			"hostname", row.Hostname,
			"zones", zones,
			"records", records,
			"missing", row.Missing,
			"problem", row.Problem,
			"status", row.Status,
			"dns", inertia.P(
				"hostname", row.Hostname,
				"status", row.DNS.Status,
				"label", row.DNS.Label,
				"badgeType", row.DNS.BadgeType,
				"provider", provider,
			),
		))
	}
	return inertia.P("addresses", addresses, "rows", rows), pending, nil
}

func recordType(address string) string {
	if ip, ok := outbound.ParseIP(address); ok && ip.Is6() {
		return "AAAA"
	}
	return "A"
}

// CreateDNSRecords is ClusterDomainsSection::createDnsRecords() / DomainDns::createRecords(): it creates the missing
// records of one hostname in one zone of the team. The route needs HandleSlow because it calls the DNS provider.
var CreateDNSRecords = changing(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil, apiwrite.F("hostname", "required|string"), apiwrite.F("zoneId", "required|integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	result, err := nodedns.CreateRecords(p.unit, p.workload, phpvalue.ASCIILower(in.Text("hostname")), apiwrite.Int(in.Get("zoneId")))
	if err != nil {
		return nil, err
	}
	message := phpvalue.EscapeHTML(result.Message)
	if result.Success {
		return resources.Success(p.Context, message)
	}
	return resources.Error(p.Context, message)
})
