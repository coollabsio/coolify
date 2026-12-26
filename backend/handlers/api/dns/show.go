// Package dns has the API actions of provider zones and managed DNS records.
// Its reads contact no DNS provider.
package dns

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/internal/access"
	"app/internal/dns"
	"app/internal/phpvalue"
)

type Handler struct {
	DB      *sql.DB
	Effects *access.Effects
	Cloud   bool
}

func respond(w http.ResponseWriter, status int, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(result)
}

func failure(w http.ResponseWriter) {
	respond(w, 500, map[string]string{"message": "Server Error"})
}

type zone struct {
	name           string
	account        *string
	token, label   string
	records        int64
	auto, proxying bool
}

func (h Handler) zones(ctx context.Context, team int64, order string) ([]zone, error) {
	rows, err := h.DB.QueryContext(ctx, `
        SELECT z.name,z.account_name,t.uuid,t.name,
            (SELECT count(*) FROM managed_dns_records r WHERE r.dns_provider_zone_id=z.id),
            (t.metadata::jsonb->'automatic_dns') IS DISTINCT FROM 'false'::jsonb,
            t.provider='cloudflare' AND (t.metadata::jsonb->'proxied_dns') IS NOT DISTINCT FROM 'true'::jsonb
        FROM dns_provider_zones z JOIN integration_tokens t ON t.id=z.integration_token_id
        WHERE t.team_id=$1 AND t.provider IN ('cloudflare','hetzner','digitalocean') ORDER BY `+order, team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []zone
	for rows.Next() {
		var z zone
		if err := rows.Scan(&z.name, &z.account, &z.token, &z.label, &z.records, &z.auto, &z.proxying); err != nil {
			return nil, err
		}
		list = append(list, z)
	}
	return list, rows.Err()
}

// Zones needs a team admin, because it names the credentials of the team.
func (h Handler) Zones(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Admin {
		h.Effects.AuditPolicyDenied(r, h.DB, h.Cloud, &p)
		respond(w, 403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
		return
	}
	list, err := h.zones(r.Context(), p.TeamID, "z.name,z.id")
	if err != nil {
		failure(w)
		return
	}
	items := []map[string]any{}
	for _, z := range list {
		items = append(items, map[string]any{"zone": z.name, "account_name": z.account, "integration_token_uuid": z.token,
			"integration_token_name": z.label, "managed_records_count": z.records})
	}
	respond(w, 200, items)
}

const applicationTarget = `
    SELECT r.id,p.uuid,e.uuid,s.id,r.fqdn,r.docker_compose_domains
    FROM applications r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
    LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
    LEFT JOIN swarm_dockers w ON w.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker'
    LEFT JOIN servers s ON s.id=COALESCE(d.server_id,w.server_id) AND s.team_id=p.team_id AND s.deleted_at IS NULL
    WHERE r.uuid=$1 AND p.team_id=$2 AND r.deleted_at IS NULL`

const serviceTarget = `
    SELECT r.id,p.uuid,e.uuid,s.id,NULL,NULL
    FROM services r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
    LEFT JOIN servers s ON s.id=r.server_id AND s.team_id=p.team_id AND s.deleted_at IS NULL
    WHERE r.uuid=$1 AND p.team_id=$2 AND r.deleted_at IS NULL`

func (h Handler) Application(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.status(w, r, p, applicationTarget, "Application")
}

func (h Handler) Service(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.status(w, r, p, serviceTarget, "Service")
}

func (h Handler) status(w http.ResponseWriter, r *http.Request, p access.Principal, query, kind string) {
	ctx, uuid := r.Context(), r.PathValue("uuid")
	var id int64
	var server sql.NullInt64
	var project, environment string
	var fqdn, compose sql.NullString
	err := h.DB.QueryRowContext(ctx, query, uuid, p.TeamID).Scan(&id, &project, &environment, &server, &fqdn, &compose)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !p.CanReadResource(project, environment, uuid)) {
		respond(w, 404, map[string]string{"message": kind + " not found."})
		return
	}
	if err != nil {
		failure(w)
		return
	}
	names := dns.Hostnames(fqdn.String, compose.String)
	if kind == "Service" {
		if names, err = h.serviceHostnames(ctx, id); err != nil {
			failure(w)
			return
		}
	}
	slices.SortFunc(names, phpvalue.Compare)
	names = slices.Compact(names)

	records, err := h.records(ctx, p.TeamID, names)
	if err != nil {
		failure(w)
		return
	}
	zones, err := h.zones(ctx, p.TeamID, "z.id")
	if err != nil {
		failure(w)
		return
	}
	hosts := []map[string]any{}
	for _, name := range names {
		found := records[name]
		if found == nil {
			found = []json.RawMessage{}
		}
		hosts = append(hosts, map[string]any{"hostname": name, "providers": providers(zones, name), "records": found})
	}
	var known dns.Addresses
	if server.Valid {
		if known, err = dns.ServerAddresses(ctx, h.DB, server.Int64); err != nil {
			failure(w)
			return
		}
	}
	public := known.Public()
	var first *string
	if len(public) > 0 {
		first = &public[0]
	}
	respond(w, 200, map[string]any{"default_address": first, "public_addresses": public, "hostnames": hosts})
}

func (h Handler) serviceHostnames(ctx context.Context, id int64) ([]string, error) {
	rows, err := h.DB.QueryContext(ctx, `SELECT coalesce(fqdn,'') FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var fqdn string
		if err := rows.Scan(&fqdn); err != nil {
			return nil, err
		}
		names = append(names, dns.Hostnames(fqdn, "")...)
	}
	return names, rows.Err()
}

// providers returns the zones with the longest name that contain the host.
func providers(zones []zone, hostname string) []map[string]any {
	longest := 0
	matches := func(z zone) bool { return hostname == z.name || strings.HasSuffix(hostname, "."+z.name) }
	for _, z := range zones {
		if matches(z) {
			longest = max(longest, len(z.name))
		}
	}
	items := []map[string]any{}
	for _, z := range zones {
		if matches(z) && len(z.name) == longest {
			items = append(items, map[string]any{"integration_token_uuid": z.token, "integration_token_name": z.label,
				"zone": z.name, "automatic_dns": z.auto, "proxied_dns": z.proxying})
		}
	}
	return items
}

func (h Handler) records(ctx context.Context, team int64, names []string) (map[string][]json.RawMessage, error) {
	rows, err := h.DB.QueryContext(ctx, `
        SELECT r.name,jsonb_build_object('uuid',r.uuid,'hostname',r.name,'type',r.type,'address',r.content,
            'owned',r.owned,'integration_token_uuid',t.uuid)
        FROM managed_dns_records r LEFT JOIN integration_tokens t ON t.id=r.integration_token_id AND t.team_id=r.team_id
        WHERE r.team_id=$1 AND r.name=ANY($2) ORDER BY r.id`, team, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := map[string][]json.RawMessage{}
	for rows.Next() {
		var name string
		var item []byte
		if err := rows.Scan(&name, &item); err != nil {
			return nil, err
		}
		records[name] = append(records[name], item)
	}
	return records, rows.Err()
}
