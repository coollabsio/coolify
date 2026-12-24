package dns

import (
	"errors"
	"slices"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/handoff"
)

// Result is ManagedDnsDeletionResult. The empty value is null: the reference was
// released and the record was kept.
type Result string

const (
	Deleted           Result = "deleted"
	AlreadyGone       Result = "already_gone"
	NotOwned          Result = "not_owned"
	ChangedExternally Result = "changed_externally"
	Failed            Result = "failed" // The provider did not answer. Try again later.
	Busy              Result = "busy"   // Another change holds the hostname. Nothing changed.
)

func (r Result) Retry() bool { return r == Failed || r == Busy }

func (r Result) worse(next Result) Result {
	rank := map[Result]int{"": 0, Deleted: 1, AlreadyGone: 1, NotOwned: 1, ChangedExternally: 2, Busy: 3, Failed: 4}
	if rank[next] > rank[r] {
		return next
	}
	return r
}

// Key is a resource as "morph class|id".
type Key string

func KeyOf(rec *apiwrite.Record) Key { return key(rec.Model.Class, rec.ID()) }

func key(class string, id int64) Key { return Key(class + "|" + strconv.FormatInt(id, 10)) }

func keysOf(records []*apiwrite.Record) []Key {
	keys := []Key{}
	for _, rec := range records {
		keys = append(keys, KeyOf(rec))
	}
	return keys
}

// HostnamesOf are the hostnames that an application, preview or service
// application stores.
func HostnamesOf(rec *apiwrite.Record) []string {
	return Hostnames(apiwrite.String(rec.Raw("fqdn")), apiwrite.String(rec.Raw("docker_compose_domains")))
}

func (m *Manager) fresh(rec *apiwrite.Record) (*apiwrite.Record, error) {
	list, err := m.u.List(rec.Model.Type, "id", "id=$1", rec.ID())
	if err != nil || len(list) == 0 {
		return rec, err
	}
	return list[0], nil
}

// QueueReleaseOfRemoved queues the release of the hostnames that the resource
// used before a domain edit and no longer uses. Call it after the save.
func (m *Manager) QueueReleaseOfRemoved(rec *apiwrite.Record, previous []string, team int64) error {
	current, err := m.fresh(rec)
	if err != nil {
		return err
	}
	used := HostnamesOf(current)
	removed := []string{}
	for _, hostname := range previous {
		if hostname = Normalize(hostname); !slices.Contains(used, hostname) && !slices.Contains(removed, hostname) {
			removed = append(removed, hostname)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	referenced, err := m.u.Exists(`managed_dns_records r WHERE team_id=$1 AND name=ANY($2) AND EXISTS(
 SELECT 1 FROM managed_dns_record_references f WHERE f.managed_dns_record_id=r.id AND f.resource_type=$3 AND f.resource_id=$4)`, team, removed, rec.Model.Class, rec.ID())
	if err == nil && referenced {
		m.u.Dispatch(handoff.Job{Class: `App\Jobs\ReleaseRemovedDnsHostnamesJob`, Args: handoff.Args{
			"resourceType": rec.Model.Class, "resourceId": rec.ID(), "teamId": team, "hostnames": removed}})
	}
	return err
}

// ReleaseHostname releases the reference of the resource to the managed records
// of a hostname. It does nothing while the resource uses the hostname.
func (m *Manager) ReleaseHostname(rec *apiwrite.Record, hostname string, team int64, deleteRecord bool) (Result, error) {
	hostname = Normalize(hostname)
	current, err := m.fresh(rec)
	if err != nil || slices.Contains(HostnamesOf(current), hostname) {
		return "", err
	}
	keys := []Key{KeyOf(rec)}
	records, err := m.referencing(keys, "team_id=$2 AND name=$3", team, hostname)
	if err != nil {
		return "", err
	}
	worst := Result("")
	for _, record := range records {
		result, err := m.release(record, keys, deleteRecord, rec)
		if err != nil {
			return "", err
		}
		worst = worst.worse(result)
	}
	return worst, nil
}

// referencing lists the managed records that one of the keys references. The
// condition starts at $2.
func (m *Manager) referencing(keys []Key, where string, args ...any) ([]*apiwrite.Record, error) {
	return m.u.List("managed_dns_record", "id", where+` AND EXISTS(SELECT 1 FROM managed_dns_record_references f
 WHERE f.managed_dns_record_id=managed_dns_records.id AND f.resource_type||'|'||f.resource_id=ANY($1))`, append([]any{keyTexts(keys)}, args...)...)
}

func keyTexts(keys []Key) []string {
	out := []string{}
	for _, key := range keys {
		out = append(out, string(key))
	}
	return out
}

// ReleaseResource releases every reference of a deleted resource, and of the
// previews of an application. It is false when a release must run again.
func (m *Manager) ReleaseResource(class string, id int64) (bool, error) {
	keys := []Key{key(class, id)}
	if class == apiwrite.ModelOf("application").Class {
		rows, err := m.u.Tx.QueryContext(m.u.Ctx, "SELECT id FROM application_previews WHERE application_id=$1 ORDER BY id", id)
		if err != nil {
			return false, err
		}
		defer rows.Close()
		for rows.Next() {
			var preview int64
			if err := rows.Scan(&preview); err != nil {
				return false, err
			}
			keys = append(keys, key(apiwrite.ModelOf("application_preview").Class, preview))
		}
		if err := rows.Err(); err != nil {
			return false, err
		}
	}
	records, err := m.referencing(keys, "true")
	if err != nil {
		return false, err
	}
	done := true
	for _, record := range records {
		result, err := m.release(record, keys, true, nil)
		if err != nil && m.u.Ctx.Err() != nil {
			return false, err
		}
		done = done && err == nil && !result.Retry()
	}
	return done, nil
}

// release runs under the lock of the hostname. So a create for the hostname
// finishes before the check of its users, or starts after the record is gone.
// context is the resource of a hostname release. It keeps the record when it
// uses the hostname again.
func (m *Manager) release(record *apiwrite.Record, releasing []Key, deleteRecord bool, context *apiwrite.Record) (result Result, err error) {
	err = m.locked(apiwrite.Int(record.Raw("team_id")), record.Text("name"), func() error {
		result, err = m.releaseLocked(record.ID(), releasing, deleteRecord, context)
		return err
	})
	if errors.Is(err, ErrBusy) {
		return Busy, m.auditSkipped(record, "hostname_busy", "warning")
	}
	return result, err
}

func (m *Manager) releaseLocked(id int64, releasing []Key, deleteRecord bool, context *apiwrite.Record) (Result, error) {
	list, err := m.u.List("managed_dns_record", "id", "id=$1", id)
	if err != nil || len(list) == 0 {
		return "", err
	}
	record := list[0]
	if context != nil {
		current, err := m.fresh(context)
		if err != nil || slices.Contains(HostnamesOf(current), record.Text("name")) {
			return "", err
		}
	}
	live, err := m.liveReferences(record, releasing)
	if err != nil {
		return "", err
	}
	if live {
		return "", m.deleteReferences(record, releasing)
	}
	users, err := m.usersOf(record.Text("name"), releasing)
	if err != nil {
		return "", err
	}
	if len(users) > 0 {
		var sameTeam []*apiwrite.Record
		for _, user := range users {
			team, found, err := m.teamOf(user)
			if err != nil {
				return "", err
			}
			if found && team == apiwrite.Int(record.Raw("team_id")) {
				sameTeam = append(sameTeam, user)
			}
		}
		if len(sameTeam) == 0 {
			return "", m.forget(record, "hostname_used_by_another_team", "warning")
		}
		if err := m.reference(record, sameTeam); err != nil {
			return "", err
		}
		return "", m.deleteReferences(record, releasing)
	}
	if !apiwrite.Bool(record.Raw("owned")) {
		return NotOwned, m.forget(record, "not_owned", "info")
	}
	if !deleteRecord {
		return "", m.forget(record, "kept_by_user", "info")
	}
	result, err := m.deleteRecord(record, context)
	switch {
	case err != nil:
	case result == ChangedExternally:
		err = m.forget(record, "remote_record_changed", "warning")
	case result == Failed:
		err = m.auditSkipped(record, "provider_unavailable", "warning")
	}
	return result, err
}

// referencedTables are the resources that can reference a record.
var referencedTables = map[string]string{
	`App\Models\Application`:        "applications WHERE deleted_at IS NULL AND id=$1",
	`App\Models\ApplicationPreview`: "application_previews WHERE deleted_at IS NULL AND id=$1",
	`App\Models\ServiceApplication`: "service_applications WHERE deleted_at IS NULL AND id=$1",
	`App\Models\Server`:             "servers WHERE deleted_at IS NULL AND id=$1",
}

// liveReferences tells if a resource outside the keys references the record. It
// deletes the references of deleted resources.
func (m *Manager) liveReferences(record *apiwrite.Record, releasing []Key) (bool, error) {
	references, err := m.u.List("managed_dns_record_reference", "id", "managed_dns_record_id=$1", record.ID())
	if err != nil {
		return false, err
	}
	live := false
	for _, reference := range references {
		class, id := reference.Text("resource_type"), apiwrite.Int(reference.Raw("resource_id"))
		if slices.Contains(releasing, key(class, id)) {
			continue
		}
		found, err := m.exists(class, id)
		if err != nil {
			return false, err
		}
		live = live || found
		if !found {
			if err := m.u.Delete(reference); err != nil {
				return false, err
			}
		}
	}
	return live, nil
}

func (m *Manager) exists(class string, id int64) (bool, error) {
	table, known := referencedTables[class]
	if !known {
		return false, errors.New("unknown resource of a DNS record: " + class)
	}
	return m.u.Exists(table, id)
}

// deleteRecord deletes the provider record only when it still has the ownership
// comment and the value of Coolify. It removes the row when the record is gone.
func (m *Manager) deleteRecord(record, resource *apiwrite.Record) (Result, error) {
	zones, err := m.loadZones("z.id=$1", record.Raw("dns_provider_zone_id"))
	if err != nil {
		return "", err
	}
	if len(zones) == 0 {
		return Failed, nil
	}
	z := zones[0]
	if err := m.u.Commit(); err != nil {
		return "", err
	}
	result := Deleted
	outcome := func() error {
		api, err := m.api(z.Token)
		if err != nil {
			return err
		}
		remote, err := api.find(z, record.Text("provider_record_id"))
		switch {
		case err != nil:
			return err
		case remote == nil:
			result = AlreadyGone
			return nil
		case remote.Type != record.Text("type") || remote.Name != record.Text("name") || !SameAddress(remote.Content, record.Text("content")) || !owns(record, remote.Comment):
			result = ChangedExternally
			return nil
		}
		removed, err := api.remove(z, *remote)
		if !removed {
			result = AlreadyGone
		}
		return err
	}()
	if outcome != nil {
		return Failed, m.u.Ctx.Err()
	}
	if result == ChangedExternally {
		return result, nil
	}
	if err := m.u.Delete(record); err != nil {
		return "", err
	}
	action := "already_deleted"
	if result == Deleted {
		action = "deleted"
	}
	return result, m.audit(action, z.Token, z.Name, record.Text("name"), resource)
}

// IsUnusedCoolifyRecord is true when the comment proves that Coolify created
// the provider record and no other resource references it or uses the hostname.
func (m *Manager) IsUnusedCoolifyRecord(z *Zone, recordID string, comment *string, hostname string, resources []*apiwrite.Record) (bool, error) {
	if len(resources) == 0 {
		return false, nil
	}
	record, err := m.u.Load("managed_dns_record", "dns_provider_zone_id=$1 AND provider_record_id=$2", z.ID, recordID)
	if err != nil || record == nil || !apiwrite.Bool(record.Raw("owned")) || !owns(record, comment) {
		return false, err
	}
	keys := keysOf(resources)
	references, err := m.u.List("managed_dns_record_reference", "id", "managed_dns_record_id=$1", record.ID())
	if err != nil {
		return false, err
	}
	for _, reference := range references {
		class, id := reference.Text("resource_type"), apiwrite.Int(reference.Raw("resource_id"))
		if slices.Contains(keys, key(class, id)) {
			continue
		}
		if found, err := m.exists(class, id); err != nil || found {
			return false, err
		}
	}
	users, err := m.usersOf(hostname, keys)
	return err == nil && len(users) == 0, err
}

// usersOf lists the live applications, previews and service applications of any
// team that use the hostname, except the given ones.
func (m *Manager) usersOf(hostname string, except []Key) ([]*apiwrite.Record, error) {
	hostname = Normalize(hostname)
	const domains = "(LOWER(fqdn) LIKE $1 OR LOWER(docker_compose_domains) LIKE $1)"
	var users []*apiwrite.Record
	for _, source := range []struct{ kind, where string }{
		// Labels that the user manages can be encoded, so each such application is a candidate.
		{"application", domains + ` OR custom_labels IS NOT NULL AND EXISTS(
 SELECT 1 FROM application_settings s WHERE s.application_id=applications.id AND NOT s.is_container_label_readonly_enabled)`},
		{"application_preview", domains},
		{"service_application", "LOWER(fqdn) LIKE $1"},
	} {
		list, err := m.u.List(source.kind, "id", source.where, "%"+hostname+"%")
		if err != nil {
			return nil, err
		}
		for _, rec := range list {
			if slices.Contains(except, KeyOf(rec)) {
				continue
			}
			used := slices.Contains(HostnamesOf(rec), hostname)
			if !used && source.kind == "application" {
				if used, err = m.routes(rec, hostname); err != nil {
					return nil, err
				}
			}
			if used {
				users = append(users, rec)
			}
		}
	}
	return users, nil
}

// routes tells if labels that the user manages send the hostname to the application.
func (m *Manager) routes(application *apiwrite.Record, hostname string) (bool, error) {
	if application.Text("build_pack") == "dockercompose" || !slices.Contains(labelHostnames(application.Text("custom_labels")), hostname) {
		return false, nil
	}
	return m.u.Exists("application_settings WHERE application_id=$1 AND NOT is_container_label_readonly_enabled", application.ID())
}

func (m *Manager) teamOf(rec *apiwrite.Record) (int64, bool, error) {
	const project = " JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id WHERE "
	query := "SELECT p.team_id FROM applications r" + project + "r.id=$1"
	switch rec.Model.Type {
	case "application_preview":
		query = "SELECT p.team_id FROM application_previews v JOIN applications r ON r.id=v.application_id AND r.deleted_at IS NULL" + project + "v.id=$1"
	case "service_application":
		query = "SELECT p.team_id FROM service_applications a JOIN services r ON r.id=a.service_id AND r.deleted_at IS NULL" + project + "a.id=$1"
	}
	rows, err := m.u.Tx.QueryContext(m.u.Ctx, query, rec.ID())
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	var team int64
	found := rows.Next()
	if found {
		err = rows.Scan(&team)
	}
	return team, found, errors.Join(err, rows.Err())
}

func (m *Manager) deleteReferences(record *apiwrite.Record, keys []Key) error {
	_, err := m.u.Tx.ExecContext(m.u.Ctx, "DELETE FROM managed_dns_record_references WHERE managed_dns_record_id=$1 AND resource_type||'|'||resource_id=ANY($2)", record.ID(), keyTexts(keys))
	return err
}

// forget stops tracking the record without a change at the provider.
func (m *Manager) forget(record *apiwrite.Record, reason, level string) error {
	if err := m.u.Delete(record); err != nil {
		return err
	}
	return m.auditSkipped(record, reason, level)
}

func (m *Manager) auditSkipped(record *apiwrite.Record, reason, level string) error {
	token, err := m.u.List("integration_token", "id", "id=$1", record.Raw("integration_token_id"))
	if err != nil {
		return err
	}
	var provider any
	if len(token) > 0 {
		provider = token[0].Raw("provider")
	}
	return m.u.Audit(m.source()+".dns_record.delete_skipped", apiwrite.M("team_id", record.Raw("team_id"), "hostname", record.Text("name"),
		"provider", provider, "reason", reason), level)
}
