package dns

import (
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/models"
)

// Mismatch is the end of the check in validateDNSEntry(): "" when the custom DNS servers send the domain to the server, else the
// text that tells the user which record to add. Unlike CheckDomain, it does not ask the resolver of the system. It commits first.
func (m *Manager) Mismatch(url string, server *apiwrite.Record) (string, error) {
	known, err := ServerAddresses(m.u.Ctx, m.u.Tx, server.ID())
	if err != nil {
		return "", err
	}
	target, shown := known.Target, known.Target
	if shown == "" {
		shown = apiwrite.ServerIP(server)
	}
	address, err := php.NewURL(url)
	if err != nil {
		return "", err
	}
	servers, err := models.Value[models.InstanceSettings, *string](m.u.Ctx, "custom_dns_servers", "id=0")
	if err != nil {
		return "", err
	}
	if strings.Contains(address.Host, sslip) {
		return "", nil
	}
	if err := m.u.Commit(); err != nil {
		return "", err
	}
	for resolver := range strings.SplitSeq(phpvalue.OrEmpty(servers), ",") {
		if resolver == "" {
			continue
		}
		answers, err := queryServer(m.u.Ctx, resolver, address.Host, guidanceType(target) == "AAAA", 5*time.Second)
		if m.u.Ctx.Err() != nil {
			return "", m.u.Ctx.Err()
		}
		if err != nil {
			continue
		}
		for _, ip := range answers {
			if target != "" && SameAddress(ip.String(), target) {
				return "", nil
			}
			if isCloudflare(ip) {
				elsewhere, err := m.SendsToAnotherServer(server.ID(), apiwrite.Int(server.Raw("team_id")), address.Host, target, 5*time.Second)
				if err != nil {
					return "", err
				}
				if elsewhere {
					return guidance(shown), nil
				}
				return "", nil
			}
		}
	}
	return guidance(shown), nil
}
