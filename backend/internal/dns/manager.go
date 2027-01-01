// Package dns manages DNS records at the DNS providers of a team, as
// app/Services/Dns does. Routes, live jobs and deployments use it.
//
// Every change of a hostname runs under one lock, and a record at a provider is
// changed or deleted only when Coolify created it. A Manager belongs to one
// Unit. Its changes commit in steps, because no transaction stays open with
// locked rows during a request to a provider.
package dns

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/cryptreader"
	"app/internal/outbound"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

// TeamWideAccessMessage is the reason of ErrTeamWideAccess.
const TeamWideAccessMessage = "You need write access on the whole team to change a DNS record that Coolify did not create or that other resources use."

// NoPublicAddressMessage is DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE.
const NoPublicAddressMessage = "The server has no public IP address; add the DNS record manually."

var (
	// ErrBusy means that another change holds the lock of the hostname.
	ErrBusy = apiwrite.ErrLockTimeout
	// ErrTeamWideAccess is the AuthorizationException of a caller without write
	// access on the whole team.
	ErrTeamWideAccess = errors.New(TeamWideAccessMessage)
)

// Conflict is DnsRecordConflictException: another record uses the hostname.
type Conflict struct {
	RecordID, Current, Proposed string
	Comment                     *string
}

func (c *Conflict) Error() string { return "DNS record already points to " + c.Current + "." }

// Zone is a zone of a connected DNS provider of the team.
type Zone struct {
	ID         int64
	ProviderID string
	Name       string
	Token      Token
}

// Token is the integration token of a zone.
type Token struct {
	ID, Team             int64
	UUID, Name, Provider string
	Automatic, Proxied   bool
	secret               string // Encrypted.
}

var providerNames = map[string]string{"cloudflare": "Cloudflare", "hetzner": "Hetzner DNS", "digitalocean": "DigitalOcean DNS",
	"doppler": "Doppler", "infisical": "Infisical", "vault": "HashiCorp Vault"}

// ProviderName is IntegrationToken::providerName().
func (t Token) ProviderName() string {
	if name := providerNames[t.Provider]; name != "" {
		return name
	}
	if t.Provider == "" {
		return ""
	}
	return strings.ToUpper(t.Provider[:1]) + t.Provider[1:]
}

// Manager is DnsRecordManager and ManagedDnsRecordCleanup.
type Manager struct {
	u     *apiwrite.Unit
	zones map[int64][]*Zone
}

func New(u *apiwrite.Unit) *Manager { return &Manager{u: u, zones: map[int64][]*Zone{}} }

const zoneColumns = `z.id,z.provider_zone_id,z.name,t.id,t.team_id,t.uuid,t.name,t.provider,t.token,
 t.provider IN ('cloudflare','hetzner','digitalocean') AND (t.metadata::jsonb->'automatic_dns') IS DISTINCT FROM 'false'::jsonb,
 t.provider='cloudflare' AND (t.metadata::jsonb->'proxied_dns') IS NOT DISTINCT FROM 'true'::jsonb
 FROM dns_provider_zones z JOIN integration_tokens t ON t.id=z.integration_token_id`

func (m *Manager) loadZones(where string, args ...any) ([]*Zone, error) {
	rows, err := m.u.Tx.QueryContext(m.u.Ctx, "SELECT "+zoneColumns+" WHERE "+where+" ORDER BY z.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*Zone
	for rows.Next() {
		z := &Zone{}
		if err := rows.Scan(&z.ID, &z.ProviderID, &z.Name, &z.Token.ID, &z.Token.Team, &z.Token.UUID, &z.Token.Name, &z.Token.Provider, &z.Token.secret,
			&z.Token.Automatic, &z.Token.Proxied); err != nil {
			return nil, err
		}
		list = append(list, z)
	}
	return list, rows.Err()
}

// Zone loads one zone of the team, or nil.
func (m *Manager) Zone(team, id int64) (*Zone, error) {
	list, err := m.loadZones("t.team_id=$1 AND z.id=$2", team, id)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// FindZones returns the zones with the longest name that manage the hostname,
// of one provider when provider is set.
func (m *Manager) FindZones(team int64, hostname, provider string) ([]*Zone, error) {
	if _, found := m.zones[team]; !found {
		list, err := m.loadZones("t.team_id=$1 AND t.provider IN ('cloudflare','hetzner','digitalocean')", team)
		if err != nil {
			return nil, err
		}
		m.zones[team] = list
	}
	hostname = Normalize(hostname)
	var matches []*Zone
	for _, z := range m.zones[team] {
		if (provider == "" || z.Token.Provider == provider) && (hostname == z.Name || strings.HasSuffix(hostname, "."+z.Name)) {
			if len(matches) > 0 && len(z.Name) > len(matches[0].Name) {
				matches = nil
			}
			if len(matches) == 0 || len(z.Name) == len(matches[0].Name) {
				matches = append(matches, z)
			}
		}
	}
	return matches, nil
}

func (m *Manager) api(token Token) (provider, error) {
	secret, err := cryptreader.String(m.u.Crypt, token.secret)
	if err != nil {
		return nil, errPayload
	}
	return m.provider(token.Provider, secret)
}

var errPayload = &Error{"The payload is invalid."}

func (m *Manager) provider(name, secret string) (provider, error) {
	c := client{m.u, secret}
	switch name {
	case "cloudflare":
		return cloudflare{c}, nil
	case "hetzner":
		return hetzner{c}, nil
	case "digitalocean":
		return digitalOcean{c}, nil
	}
	return nil, &Error{Token{Provider: name}.ProviderName() + " is not a DNS provider."}
}

// SyncZones reads the zones of a token from its provider and returns their number. It commits first, so save the token
// before.
func (m *Manager) SyncZones(token *models.IntegrationToken) (int, error) {
	secret, err := token.Token.Open(m.u.Crypt)
	if err != nil {
		return 0, errPayload
	}
	zones, err := m.FetchZones(token.Provider, secret)
	if err != nil {
		return 0, err
	}
	return m.StoreZones(token, zones)
}

// Zones are the zones of a token as its provider returned them.
type Zones []remoteZone

// FetchZones reads the zones of a secret, which can belong to a token without a row.
// A caller that must not keep a token without zones saves it before StoreZones.
func (m *Manager) FetchZones(provider, secret string) (Zones, error) {
	api, err := m.provider(provider, secret)
	if err != nil {
		return nil, err
	}
	if err := m.u.Commit(); err != nil {
		return nil, err
	}
	return api.zones()
}

// StoreZones replaces the saved zones of a token. Zones with managed records stay.
func (m *Manager) StoreZones(token *models.IntegrationToken, zones Zones) (int, error) {
	delete(m.zones, token.TeamID)
	ids := []string{}
	for _, zone := range zones {
		id := apiwrite.String(zone.id)
		ids = append(ids, id)
		name := phpvalue.ASCIILower(apiwrite.String(zone.name))
		stored, err := models.Load[models.DnsProviderZone](m.u.Ctx, "integration_token_id=$1 AND provider_zone_id=$2", token.ID, id)
		if err != nil {
			return 0, err
		}
		if stored == nil {
			_, err = models.Create[models.DnsProviderZone](m.u.Ctx, apiwrite.M("provider_zone_id", id, "integration_token_id", token.ID,
				"name", name, "account_id", zone.account, "account_name", zone.accountName))
		} else {
			err = models.Update(m.u.Ctx, stored, apiwrite.M("name", name, "account_id", zone.account, "account_name", zone.accountName))
		}
		if err != nil {
			return 0, err
		}
	}
	if _, err := m.u.Tx.ExecContext(m.u.Ctx, `DELETE FROM dns_provider_zones z WHERE integration_token_id=$1 AND NOT provider_zone_id=ANY($2)
 AND NOT EXISTS(SELECT 1 FROM managed_dns_records r WHERE r.dns_provider_zone_id=z.id)`, token.ID, ids); err != nil {
		return 0, err
	}
	metadata, _ := token.Metadata.Decode().(*phpvalue.Map)
	if metadata == nil {
		metadata = apiwrite.M()
	}
	metadata.Set("zones_synced_at", phptime.ISO(m.u.Now()))
	return len(zones), models.Update(m.u.Ctx, token, apiwrite.M("metadata", metadata))
}

// SendsToAnotherServer is sendsHostnameToAnotherServer(): whether Cloudflare
// sends a proxied hostname to another server. It is false when the records of
// the team do not tell it.
func (m *Manager) SendsToAnotherServer(server, team int64, hostname, expectedIP string, timeout time.Duration) (bool, error) {
	hostname = Normalize(hostname)
	zones, err := m.FindZones(team, hostname, "cloudflare")
	if err != nil || len(zones) == 0 {
		return false, err
	}
	z := zones[0]
	known, err := ServerAddresses(m.u.Ctx, m.u.Tx, server)
	if err != nil {
		return false, err
	}
	addresses := slices.DeleteFunc([]string{expectedIP, known.V4, known.V6}, func(address string) bool { return address == "" || address == "0" })
	if len(addresses) == 0 {
		return false, nil
	}
	names := []string{hostname}
	parent := after(hostname)
	for ; strings.HasSuffix(parent, "."+z.Name); parent = after(parent) {
		names = append(names, "*."+parent)
	}
	if strings.HasSuffix(hostname, "."+z.Name) {
		names = append(names, "*."+z.Name)
	}
	api, err := m.api(z.Token)
	if err != nil {
		return false, nil
	}
	if err := m.u.Commit(); err != nil {
		return false, err
	}
	for _, name := range names {
		records, err := api.list(z, name, "", timeout)
		if err != nil {
			return false, m.u.Ctx.Err()
		}
		records = slices.DeleteFunc(records, func(r Remote) bool { return !slices.Contains([]string{"A", "AAAA", "CNAME"}, r.Type) })
		if len(records) == 0 {
			continue
		}
		here := slices.ContainsFunc(records, func(r Remote) bool {
			return r.Type == "CNAME" || slices.ContainsFunc(addresses, func(address string) bool { return SameAddress(r.Content, address) })
		})
		return !here, nil
	}
	return false, nil
}

func after(hostname string) string {
	if _, rest, found := strings.Cut(hostname, "."); found {
		return rest
	}
	return hostname
}

// Change is a record that a caller wants.
type Change struct {
	Zone              *Zone
	Hostname, Content string
	// Users are the resources that reference the record. Audit events name the first one.
	Users []*apiwrite.Record
	// OnlyUnused is for a caller without write access on the whole team: no other
	// resource may use the hostname, and a replaced record must be one that Coolify created.
	OnlyUnused bool
	// Proxied replaces the setting of the token for a new Cloudflare record.
	Proxied *bool
	// RoundRobin is for a resource with one record for each address: its own records of the hostname are not a conflict.
	RoundRobin bool
}

func (m *Manager) locked(team int64, hostname string, fn func() error) error {
	return m.u.Block("managed-dns:"+strconv.FormatInt(team, 10)+":"+Normalize(hostname), 60*time.Second, 5*time.Second, fn)
}

// Create creates the record, or references an existing record with the wanted
// content. An existing record that Coolify did not create is never marked as owned.
func (m *Manager) Create(change Change) (record *models.ManagedDnsRecord, err error) {
	if err := m.assertManagedHere(change.Users); err != nil {
		return nil, err
	}
	change.Hostname = Normalize(change.Hostname)
	err = m.locked(change.Zone.Token.Team, change.Hostname, func() error {
		if change.OnlyUnused {
			users, err := m.usersOf(change.Hostname, keysOf(change.Users))
			if err != nil {
				return err
			}
			if len(users) > 0 {
				return ErrTeamWideAccess
			}
		}
		if record, err = m.create(change); err != nil {
			return err
		}
		return m.reference(record.ID, change.Users)
	})
	return record, err
}

func (m *Manager) create(change Change) (*models.ManagedDnsRecord, error) {
	z, hostname, content := change.Zone, change.Hostname, change.Content
	api, err := m.api(z.Token)
	if err != nil {
		return nil, err
	}
	kind := recordType(content)
	remotes, err := m.conflicting(api, z, hostname, kind)
	if err != nil {
		return nil, err
	}
	for _, remote := range remotes {
		if remote.Type != kind || !SameAddress(remote.Content, content) {
			continue
		}
		if remote.ID == "" {
			return nil, &Error{z.Token.ProviderName() + " DNS records could not be checked."}
		}
		record, err := m.track(z, remote, kind, hostname, content, remote.ID)
		if err != nil {
			return nil, err
		}
		return record, m.audit("adopted", z.Token, z.Name, hostname, first(change.Users))
	}
	if change.RoundRobin {
		if remotes, err = m.withoutOwn(z, remotes, change.Users); err != nil {
			return nil, err
		}
	}
	if len(remotes) > 1 {
		return nil, several(z, hostname)
	}
	if len(remotes) == 1 {
		return nil, &Conflict{remotes[0].ID, remotes[0].Content, content, remotes[0].Comment}
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	proxied := z.Token.Proxied
	if change.Proxied != nil {
		proxied = *change.Proxied
	}
	id, err := api.create(z, kind, hostname, content, proxied, ownershipComment(uuid))
	if err != nil {
		return nil, err
	}
	record, err := models.Create[models.ManagedDnsRecord](m.u.Ctx, apiwrite.M("uuid", uuid, "team_id", z.Token.Team, "integration_token_id", z.Token.ID,
		"dns_provider_zone_id", z.ID, "provider_record_id", id, "type", kind, "name", hostname, "content", content, "owned", true))
	if err != nil {
		return nil, err
	}
	return record, m.audit("created", z.Token, z.Name, hostname, first(change.Users))
}

// withoutOwn leaves out the records that Coolify created for one of the resources.
func (m *Manager) withoutOwn(z *Zone, remotes []Remote, users []*apiwrite.Record) ([]Remote, error) {
	records, err := m.referencing(keysOf(users), "dns_provider_zone_id=$2 AND owned", z.ID)
	return slices.DeleteFunc(remotes, func(remote Remote) bool {
		return slices.ContainsFunc(records, func(record *models.ManagedDnsRecord) bool {
			return record.ProviderRecordID == remote.ID && owns(record.UUID, remote.Comment)
		})
	}), err
}

// Replace points the conflicting record at the new content. The record must
// still have the ID and the content that the conflict reported. Only the type,
// the content and, when Proxied is true, the proxy status change.
func (m *Manager) Replace(change Change, recordID, current string) (record *models.ManagedDnsRecord, err error) {
	if err := m.assertManagedHere(change.Users); err != nil {
		return nil, err
	}
	change.Hostname = Normalize(change.Hostname)
	err = m.locked(change.Zone.Token.Team, change.Hostname, func() error {
		if record, err = m.replace(change, recordID, current); err != nil {
			return err
		}
		return m.reference(record.ID, change.Users)
	})
	return record, err
}

func (m *Manager) replace(change Change, recordID, current string) (*models.ManagedDnsRecord, error) {
	z, hostname, content := change.Zone, change.Hostname, change.Content
	api, err := m.api(z.Token)
	if err != nil {
		return nil, err
	}
	kind := recordType(content)
	remotes, err := m.conflicting(api, z, hostname, kind)
	if err != nil {
		return nil, err
	}
	if len(remotes) > 1 {
		return nil, several(z, hostname)
	}
	if len(remotes) == 0 || remotes[0].ID == "" || remotes[0].ID != recordID || !SameAddress(remotes[0].Content, current) || remotes[0].Name != hostname {
		return nil, &Error{"The DNS conflict is no longer available. Check the record again."}
	}
	remote := remotes[0]
	if change.OnlyUnused {
		unused, err := m.IsUnusedCoolifyRecord(z, remote.ID, remote.Comment, hostname, change.Users)
		if err != nil {
			return nil, err
		}
		if !unused {
			return nil, ErrTeamWideAccess
		}
		if err := m.u.Commit(); err != nil {
			return nil, err
		}
	}
	id, err := api.update(z, remote, kind, content, change.Proxied != nil && *change.Proxied)
	var restored *restoredError
	if errors.As(err, &restored) {
		if _, err := m.u.Tx.ExecContext(m.u.Ctx, "UPDATE managed_dns_records SET provider_record_id=$1,updated_at=$2 WHERE dns_provider_zone_id=$3 AND provider_record_id=$4",
			restored.ID, m.u.Now().Format(time.DateTime), z.ID, remote.ID); err != nil {
			return nil, err
		}
		if err := m.u.Commit(); err != nil {
			return nil, err
		}
		return nil, &Error{restored.Error()}
	}
	if err != nil {
		return nil, err
	}
	record, err := m.track(z, remote, kind, hostname, content, id)
	if err != nil {
		return nil, err
	}
	return record, m.audit("replaced", z.Token, z.Name, hostname, first(change.Users))
}

func several(z *Zone, hostname string) error {
	return &Error{fmt.Sprintf("Several DNS records already exist for %s. Update them in %s.", hostname, z.Token.ProviderName())}
}

func first(users []*apiwrite.Record) *apiwrite.Record {
	if len(users) == 0 {
		return nil
	}
	return users[0]
}

// conflicting lists the records that block a new record of the type. A CNAME
// cannot share its name with A, AAAA or CNAME records.
func (m *Manager) conflicting(api provider, z *Zone, hostname, kind string) ([]Remote, error) {
	if kind != "CNAME" {
		return api.list(z, hostname, kind, 0)
	}
	records, err := api.list(z, hostname, "", 0)
	return slices.DeleteFunc(records, func(r Remote) bool { return !slices.Contains([]string{"A", "AAAA", "CNAME"}, r.Type) }), err
}

func recordType(content string) string {
	ip, ok := outbound.ParseIP(content)
	switch {
	case !ok:
		return "CNAME"
	case ip.Is4():
		return "A"
	}
	return "AAAA"
}

const ownershipPrefix = "managed-by: coolify"

// ownershipComment proves that this instance created the record. Coolify never
// changes or deletes a record without it on its own.
func ownershipComment(uuid string) string {
	instance := config.Get().ID
	if instance == "" || instance == "0" {
		instance = "default"
	}
	return ownershipPrefix + " " + instance[:min(40, len(instance))] + "/" + uuid
}

var commentID = regexp.MustCompile(`^[A-Za-z0-9_-]+\n?$`)

func uuidFromComment(comment *string) string {
	if comment == nil {
		return ""
	}
	uuid, ok := strings.CutPrefix(*comment, ownershipComment(""))
	if !ok || !commentID.MatchString(uuid) {
		return ""
	}
	return uuid
}

func owns(uuid string, comment *string) bool {
	return comment != nil && *comment == ownershipComment(uuid)
}

// track stores a record that already exists at the provider. A new row is owned
// only when the comment has a uuid of this instance that no row uses: Coolify
// created it, but stopped before it saved the row. An owned row loses its
// ownership when the comment does not match.
func (m *Manager) track(z *Zone, remote Remote, kind, name, content, newID string) (*models.ManagedDnsRecord, error) {
	record, err := models.Load[models.ManagedDnsRecord](m.u.Ctx, "dns_provider_zone_id=$1 AND provider_record_id=$2", z.ID, remote.ID)
	if err != nil {
		return nil, err
	}
	attributes := apiwrite.M()
	if record == nil {
		uuid := uuidFromComment(remote.Comment)
		if uuid != "" {
			used, err := models.Exists[models.ManagedDnsRecord](m.u.Ctx, "uuid=$1", uuid)
			if err != nil {
				return nil, err
			}
			if used {
				uuid = ""
			}
		}
		attributes = apiwrite.M("dns_provider_zone_id", z.ID, "owned", uuid != "")
		if uuid != "" {
			attributes.Set("uuid", uuid)
		}
	} else if !owns(record.UUID, remote.Comment) {
		attributes.Set("owned", false)
	}
	attributes.Set("provider_record_id", newID)
	attributes.Set("team_id", z.Token.Team)
	attributes.Set("integration_token_id", z.Token.ID)
	attributes.Set("type", kind)
	attributes.Set("name", name)
	attributes.Set("content", content)
	if record == nil {
		return models.Create[models.ManagedDnsRecord](m.u.Ctx, attributes)
	}
	return record, models.Update(m.u.Ctx, record, attributes)
}

func (m *Manager) reference(record int64, users []*apiwrite.Record) error {
	for _, user := range users {
		found, err := models.Exists[models.ManagedDnsRecordReference](m.u.Ctx, "managed_dns_record_id=$1 AND resource_type=$2 AND resource_id=$3", record, user.Model.Class, user.ID())
		if err != nil {
			return err
		}
		if found {
			continue
		}
		if _, err := models.Create[models.ManagedDnsRecordReference](m.u.Ctx, apiwrite.M("resource_type", user.Model.Class, "resource_id", user.ID(), "managed_dns_record_id", record)); err != nil {
			return err
		}
	}
	return nil
}

var serverQueries = map[string]string{
	"server":              "SELECT id FROM servers WHERE id=$1 AND deleted_at IS NULL",
	"application":         destinationServer + " WHERE r.id=$1",
	"application_preview": destinationServer + " JOIN application_previews v ON v.application_id=r.id WHERE v.id=$1 AND r.deleted_at IS NULL",
	"service_application": "SELECT coalesce(s.server_id,-1) FROM service_applications a JOIN services s ON s.id=a.service_id WHERE a.id=$1 AND s.deleted_at IS NULL",
	"service":             "SELECT coalesce(server_id,-1) FROM services WHERE id=$1",
}

const destinationServer = `SELECT coalesce(d.server_id,w.server_id,-1) FROM applications r` + apiwrite.DestinationJoins

// serverOf is the server that runs the resource, or false.
func (m *Manager) serverOf(rec *apiwrite.Record) (int64, bool, error) {
	id := int64(-1)
	if serverQueries[rec.Model.Type] == "" {
		return id, false, nil // A cluster application runs on Nodes.
	}
	rows, err := m.u.Tx.QueryContext(m.u.Ctx, serverQueries[rec.Model.Type], rec.ID())
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(&id); err != nil {
			return 0, false, err
		}
	}
	return id, id >= 0, rows.Err()
}

// assertManagedHere refuses resources of a transferred server, because another
// Coolify instance manages their DNS records.
func (m *Manager) assertManagedHere(users []*apiwrite.Record) error {
	for _, user := range users {
		id, found, err := m.serverOf(user)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		server, err := remote.LoadServer(m.u.Ctx, m.u.Tx, id)
		if errors.Is(err, remote.ErrServerNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if err := server.AssertNotTransferredAway(); err != nil {
			return &Error{err.Error()}
		}
	}
	return nil
}

func (m *Manager) source() string {
	switch {
	case m.u.OfSession():
		return "ui"
	case m.u.HasActor():
		return "api"
	}
	return "system"
}

func (m *Manager) audit(action string, token Token, zone, hostname string, resource *apiwrite.Record) error {
	kind := "dns_record"
	var uuid, name any
	if resource != nil {
		kind, uuid, name = resource.Model.Type, resource.Raw("uuid"), resource.Get("name")
	}
	return m.u.Audit(m.source()+".dns_record."+action, apiwrite.M("team_id", token.Team, "resource", kind, kind+"_uuid", uuid, kind+"_name", name,
		"hostname", hostname, "provider", token.Provider, "zone", zone))
}

// BusyMessage tells that another change holds the lock of the hostname.
func BusyMessage(hostname string) string {
	return "Another DNS change for " + hostname + " is in progress. Try again in a few seconds."
}
