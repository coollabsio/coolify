package dns

import (
	"net/http"
	"regexp"

	"app/internal/apiwrite"
)

// Reclaim is DnsRecordManager::reclaimRecord(): it takes a record back whose resource came to this instance with a
// server. The comment at the provider must name this record, from any instance. False means that it did not work.
func (m *Manager) Reclaim(record *apiwrite.Record) (bool, error) {
	if record.Raw("dns_provider_zone_id") == nil {
		return false, nil
	}
	zones, err := m.loadZones("z.id=$1 AND t.provider IN ('cloudflare','hetzner','digitalocean')", record.Raw("dns_provider_zone_id"))
	if err != nil || len(zones) == 0 {
		return false, err
	}
	z := zones[0]
	if err := m.u.Commit(); err != nil {
		return false, err
	}
	reclaimed := false
	if m.locked(z.Token.Team, record.Text("name"), func() error {
		reclaimed, err = m.reclaim(z, record)
		return err
	}) != nil {
		return false, m.u.Ctx.Err()
	}
	return reclaimed, nil
}

func (m *Manager) reclaim(z *Zone, record *apiwrite.Record) (bool, error) {
	api, err := m.api(z.Token)
	if err != nil {
		return false, err
	}
	id := record.Text("provider_record_id")
	remote, err := api.find(z, id)
	if err != nil || remote == nil || remote.Comment == nil {
		return false, err
	}
	comment := *remote.Comment
	if !regexp.MustCompile(`^` + ownershipPrefix + ` \S+/` + regexp.QuoteMeta(record.UUID()) + `\n?$`).MatchString(comment) {
		return false, nil
	}
	if owns(record, remote.Comment) {
		return true, nil
	}
	if remote, err = api.find(z, id); err != nil || remote == nil {
		return false, err
	}
	if remote.Type != record.Text("type") || remote.Name != record.Text("name") || !SameAddress(remote.Content, record.Text("content")) || remote.Comment == nil || *remote.Comment != comment {
		return false, nil
	}
	if err := api.comment(z, *remote, ownershipComment(record.UUID())); err != nil {
		return false, err
	}
	return true, m.audit("ownership_adopted", z.Token, z.Name, record.Text("name"), nil)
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
