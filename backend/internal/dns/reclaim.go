package dns

import (
	"net/http"
	"regexp"

	"app/internal/apiwrite"
	"app/models"
)

// Reclaim is DnsRecordManager::reclaimRecord(): it takes a record back whose resource came to this instance with a
// server. The comment at the provider must name this record, from any instance. False means that it did not work.
func (m *Manager) Reclaim(record *models.ManagedDnsRecord) (bool, error) {
	z, err := m.zoneOf(record)
	if err != nil || z == nil {
		return false, err
	}
	reclaimed := false
	if m.locked(z.Token.Team, record.Name, func() error {
		reclaimed, err = m.reclaim(z, record)
		return err
	}) != nil {
		return false, m.u.Ctx.Err()
	}
	return reclaimed, nil
}

func (m *Manager) reclaim(z *Zone, record *models.ManagedDnsRecord) (bool, error) {
	api, err := m.api(z.Token)
	if err != nil {
		return false, err
	}
	remote, err := api.find(z, record.ProviderRecordID)
	if err != nil || remote == nil || remote.Comment == nil {
		return false, err
	}
	comment := *remote.Comment
	if !regexp.MustCompile(`^` + ownershipPrefix + ` \S+/` + regexp.QuoteMeta(record.UUID) + `\n?$`).MatchString(comment) {
		return false, nil
	}
	if owns(record.UUID, remote.Comment) {
		return true, nil
	}
	return m.adopt(z, api, record, comment)
}

func (c cloudflare) comment(z *Zone, remote Remote, comment string) error {
	r, err := c.do(http.MethodPatch, c.url(z, remote.ID), apiwrite.M("comment", comment), 0)
	if err != nil {
		return err
	}
	return c.check(r, "Cloudflare could not update the DNS record.")
}

func (c hetzner) comment(z *Zone, remote Remote, comment string) error {
	records := []any{apiwrite.M("value", recordValue(remote.Type, remote.Content), "comment", comment)}
	_, err := c.change(c.url(z, remote.ID)+"/actions/update_records", apiwrite.M("records", records), "Hetzner could not update the DNS record.")
	return err
}

func (c digitalOcean) comment(z *Zone, remote Remote, comment string) error {
	return c.writeMark(z, remote.Name, remote.Type, remote.ID, comment)
}
