package dns

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/models"
)

// QueuePreviewRecords skips records already linked to this preview at the current address.
func (m *Manager) QueuePreviewRecords(id, team int64) ([]string, error) {
	list, err := m.u.List("application_preview", "id", "id=$1", id)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	rec := list[0]
	owner, found, err := m.teamOf(rec)
	if err != nil || !found || owner != team {
		return nil, err
	}
	resource := m.Resource(rec, team, false)
	addresses, err := resource.addresses()
	if err != nil || addresses.First() == "" {
		return nil, err
	}
	records, err := m.referencing([]Key{KeyOf(rec)}, "team_id=$2 AND content=$3", team, addresses.First())
	if err != nil {
		return nil, err
	}
	var configured []string
	for _, record := range records {
		configured = append(configured, record.Name)
	}
	return resource.QueueAutomatic(configured)
}

func (m *Manager) ReleasePreviewHostnames(rec *apiwrite.Record, previous []string) error {
	team, found, err := m.teamOf(rec)
	if err != nil || !found {
		return err
	}
	return m.QueueReleaseOfRemoved(rec, previous, team)
}

func PreviewStatusKey(url string, service *string) string {
	sum := sha256.Sum256([]byte(url + "|" + phpvalue.OrEmpty(service)))
	return hex.EncodeToString(sum[:])
}

type PreviewDomain struct {
	URL     string
	Service *string
}

func PreviewDomains(preview *models.ApplicationPreview, isCompose bool) []PreviewDomain {
	var entries []PreviewDomain
	add := func(urls *string, service *string) {
		for url := range strings.SplitSeq(phpvalue.OrEmpty(urls), ",") {
			if url = phpvalue.Trim(url); url != "" {
				entries = append(entries, PreviewDomain{url, service})
			}
		}
	}
	if !isCompose {
		add(preview.FQDN, nil)
	} else if domains, ok := php.DecodeJSON(phpvalue.OrEmpty(preview.DockerComposeDomains)).(*php.Array); ok {
		for _, service := range domains.StringKeys() {
			add(compose.DomainText(domains.Get(service)), &service)
		}
	}
	return entries
}

// StorePreviewStatus updates only the URLs that still use this hostname.
func (m *Manager) StorePreviewStatus(id, team int64, hostname string, success bool, message string) error {
	rec, err := m.u.Load("application_preview", "id=$1", id)
	if err != nil || rec == nil {
		return err
	}
	owner, found, err := m.teamOf(rec)
	if err != nil || !found || owner != team {
		return err
	}
	preview, err := models.Of[models.ApplicationPreview](rec)
	if err != nil {
		return err
	}
	isCompose, err := m.u.Exists("applications WHERE id=$1 AND build_pack='dockercompose'", preview.ApplicationID)
	if err != nil {
		return err
	}
	statuses, _ := rec.Get("domain_dns_statuses").(*apiwrite.Map)
	if statuses == nil {
		statuses = apiwrite.M()
	}
	status := "failed"
	if success {
		status = "ok"
	}
	changed := false
	for _, entry := range PreviewDomains(preview, isCompose) {
		parsed, ok := phpvalue.ParseURL(entry.URL)
		if !ok || parsed.Host == "" || Normalize(parsed.Host) != trimmed(hostname) {
			continue
		}
		statuses.Set(PreviewStatusKey(entry.URL, entry.Service), apiwrite.M("status", status, "message", message, "check_id", nil))
		changed = true
	}
	if !changed {
		return nil
	}
	if err := rec.Set("domain_dns_statuses", statuses); err != nil {
		return err
	}
	return m.u.SaveQuietly(rec)
}
