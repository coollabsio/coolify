package dns

import (
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/models"
)

// Resource is ResourceDnsRecords for one application or service.
type Resource struct {
	*Manager
	Rec  *apiwrite.Record
	Team int64
	// TeamWide is the gate useTeamCredentials: the caller has write access on the
	// whole team. Without it, a caller can only change records of hostnames that
	// no other resource uses, and replace only records that Coolify created.
	TeamWide bool
}

// Of is the DNS of a resource for the user of an API call.
func Of(c *apiwrite.Call, resource *apiwrite.Record) *Resource {
	return New(c.Unit).Resource(resource, c.P.TeamID, c.P.Allows("write", "", "", ""))
}

func (m *Manager) Resource(rec *apiwrite.Record, team int64, teamWide bool) *Resource {
	return &Resource{m, rec, team, teamWide}
}

// models hold the domains: the application, or the applications of the service.
func (r *Resource) models() ([]*apiwrite.Record, error) {
	if r.Rec.Model.Type != "service" {
		return []*apiwrite.Record{r.Rec}, nil
	}
	return r.u.List("service_application", "id", "service_id=$1", r.Rec.ID())
}

// users are the models by hostname, and the sorted hostnames.
func (r *Resource) users() (map[string][]*apiwrite.Record, []string, error) {
	models, err := r.models()
	if err != nil {
		return nil, nil, err
	}
	users := map[string][]*apiwrite.Record{}
	names := []string{}
	for _, model := range models {
		for _, hostname := range HostnamesOf(model) {
			if users[hostname] == nil {
				names = append(names, hostname)
			}
			users[hostname] = append(users[hostname], model)
		}
	}
	slices.SortFunc(names, phpvalue.Compare)
	return users, names, nil
}

// Hostnames are all hostnames of the resource, sorted.
func (r *Resource) Hostnames() ([]string, error) {
	_, names, err := r.users()
	return names, err
}

func (r *Resource) addresses() (Addresses, error) {
	server, found, err := r.serverOf(r.Rec)
	if err != nil || !found {
		return Addresses{}, err
	}
	return ServerAddresses(r.u.Ctx, r.u.Tx, server)
}

func trimmed(hostname string) string { return Normalize(phpvalue.Trim(hostname)) }

func invalid(field, message string) error { return apiwrite.InvalidField(field, message) }

func (r *Resource) prepare(hostname string, token, content *string) (Change, error) {
	change := Change{Hostname: trimmed(hostname), OnlyUnused: !r.TeamWide}
	users, _, err := r.users()
	if err != nil {
		return change, err
	}
	hostname = change.Hostname
	if change.Users = users[hostname]; change.Users == nil {
		return change, invalid("hostname", hostname+" is not a domain of this resource.")
	}
	if ok, err := r.mayClaim(hostname); err != nil {
		return change, err
	} else if !ok {
		return change, ErrTeamWideAccess
	}
	addresses, err := r.addresses()
	if err != nil {
		return change, err
	}
	if len(addresses.Public()) == 0 {
		return change, invalid("address", NoPublicAddressMessage)
	}
	change.Content = addresses.First()
	if content != nil {
		change.Content = addresses.Content(*content)
	}
	if change.Content == "" {
		return change, invalid("address", "The address must be a public address of the server: "+strings.Join(addresses.Public(), ", ")+".")
	}
	zones, err := r.FindZones(r.Team, hostname, "")
	if err != nil {
		return change, err
	}
	var uuids []string
	if token != nil {
		zones = slices.DeleteFunc(slices.Clone(zones), func(z *Zone) bool { return z.Token.UUID != *token })
	}
	for _, z := range zones {
		uuids = append(uuids, z.Token.UUID)
	}
	switch len(zones) {
	case 0:
		return change, invalid("integration_token_uuid", "No connected DNS provider of the team manages "+hostname+".")
	case 1:
		change.Zone = zones[0]
		return change, nil
	}
	return change, invalid("integration_token_uuid", "Several DNS providers manage "+hostname+". Set integration_token_uuid to one of: "+strings.Join(uuids, ", ")+".")
}

// Create points a hostname of the resource at its server. token and content
// choose the provider and the address. Both can be nil.
func (r *Resource) Create(hostname string, token, content *string) (*models.ManagedDnsRecord, error) {
	change, err := r.prepare(hostname, token, content)
	if err != nil {
		return nil, err
	}
	return r.Manager.Create(change)
}

// Replace points the record of a Conflict at the server.
func (r *Resource) Replace(hostname string, token *string, recordID, current string, content *string) (*models.ManagedDnsRecord, error) {
	change, err := r.prepare(hostname, token, content)
	if err != nil {
		return nil, err
	}
	return r.Manager.Replace(change, recordID, current)
}

// ErrNoRecord means that the resource references no managed record of the hostname.
var ErrNoRecord = errors.New("no managed DNS record")

// Release releases the references to a hostname that the resource no longer uses.
func (r *Resource) Release(hostname string, deleteRecord bool) (Result, error) {
	hostname = trimmed(hostname)
	users, _, err := r.users()
	if err != nil {
		return "", err
	}
	if users[hostname] != nil {
		return "", invalid("hostname", "The resource still uses "+hostname+". Remove the domain first; its DNS record is then released.")
	}
	models, err := r.models()
	if err != nil {
		return "", err
	}
	var referencing []*apiwrite.Record
	for _, model := range models {
		records, err := r.referencing([]Key{KeyOf(model)}, "team_id=$2 AND name=$3", r.Team, hostname)
		if err != nil {
			return "", err
		}
		if len(records) > 0 {
			referencing = append(referencing, model)
		}
	}
	if len(referencing) == 0 {
		return "", ErrNoRecord
	}
	var results []Result
	for _, model := range referencing {
		result, err := r.ReleaseHostname(model, hostname, r.Team, deleteRecord)
		if err != nil {
			return "", err
		}
		if result != "" {
			results = append(results, result)
		}
	}
	for _, wanted := range []func(Result) bool{Result.Retry, func(r Result) bool { return r == ChangedExternally }, func(Result) bool { return true }} {
		if i := slices.IndexFunc(results, wanted); i >= 0 {
			return results[i], nil
		}
	}
	return "", nil
}

// mayClaim tells if the caller may point the hostname at the resource with the
// token of the team.
func (r *Resource) mayClaim(hostname string) (bool, error) {
	if r.TeamWide {
		return true, nil
	}
	models, err := r.models()
	if err != nil {
		return false, err
	}
	users, err := r.usersOf(hostname, keysOf(models))
	return len(users) == 0, err
}

// QueueAutomatic queues a record for each hostname that the resource did not
// have before, when one zone of the team manages it and its token has automatic
// DNS. Call it after the save. It returns the queued hostnames.
func (r *Resource) QueueAutomatic(previous []string) ([]string, error) {
	users, names, err := r.users()
	if err != nil {
		return nil, err
	}
	zones := map[string]*Zone{}
	var queued []string
	for _, hostname := range names {
		if slices.Contains(previous, hostname) {
			continue
		}
		if ok, err := r.mayClaim(hostname); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		found, err := r.FindZones(r.Team, hostname, "")
		if err != nil {
			return nil, err
		}
		if len(found) == 1 && found[0].Token.Automatic {
			zones[hostname] = found[0]
			queued = append(queued, hostname)
		}
	}
	if len(queued) == 0 {
		return nil, nil
	}
	addresses, err := r.addresses()
	if err != nil || addresses.First() == "" {
		return nil, err
	}
	for _, hostname := range queued {
		user := users[hostname][0]
		r.u.Dispatch(handoff.Job{Class: `App\Jobs\ConfigureDnsRecordJob`, Args: handoff.Args{
			"teamId": r.Team, "zoneId": zones[hostname].ID, "resourceType": user.Model.Class, "resourceId": user.ID(),
			"hostname": hostname, "content": addresses.First(), "onlyUnusedHostname": !r.TeamWide,
		}})
	}
	return queued, nil
}

// HostnamesByModel is taken before a domain change, for QueueChanges after it.
func (r *Resource) HostnamesByModel() (map[Key][]string, error) {
	models, err := r.models()
	out := map[Key][]string{}
	for _, model := range models {
		out[KeyOf(model)] = HostnamesOf(model)
	}
	return out, err
}

// QueueChanges queues the release of the hostnames that a model no longer uses,
// and automatic records for the added hostnames. previous is empty for a new
// resource.
func (r *Resource) QueueChanges(previous map[Key][]string) error {
	models, err := r.models()
	if err != nil {
		return err
	}
	for _, model := range models {
		if before := previous[KeyOf(model)]; len(before) > 0 {
			if err := r.QueueReleaseOfRemoved(model, before, r.Team); err != nil {
				return err
			}
		}
	}
	var all []string
	for _, names := range previous {
		all = append(all, names...)
	}
	_, err = r.QueueAutomatic(all)
	return err
}

// RecordData is recordData(): a managed record in an API response.
func (m *Manager) RecordData(record *models.ManagedDnsRecord) (*apiwrite.Map, error) {
	found, err := models.Find[models.IntegrationToken](m.u.Ctx, record.IntegrationTokenID)
	if err != nil {
		return nil, err
	}
	var token any
	if found != nil {
		token = found.UUID
	}
	return apiwrite.M("uuid", record.UUID, "hostname", record.Name, "type", record.Type, "address", record.Content,
		"owned", record.Owned, "integration_token_uuid", token), nil
}
