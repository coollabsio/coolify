package apiview

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"app/internal/sqltext"
)

// Explicit projections keep new database columns private until reviewed.
// Child IDs are retained in a service response but hidden on child endpoints.
const ServiceDates = `to_char(c.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
 to_char(c.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at`

const serviceChildColumns = `c.id,c.uuid,c.name,c.human_name,c.description,c.ports,c.exposes,c.status,c.service_id,
 c.exclude_from_status,c.image,c.is_log_drain_enabled,c.is_include_timestamps,c.deleted_at,
 c.is_gzip_enabled,c.is_stripprefix_enabled,c.is_migrated,c.is_removed_from_compose,
 to_char(c.last_online_at,'YYYY-MM-DD HH24:MI:SS') AS last_online_at,` + ServiceDates

const serviceApplicationColumns = serviceChildColumns + `,c.fqdn,c.required_fqdn,c.noindex_domains,c.redirect,c.is_force_https_enabled,
 c.restart_count,c.max_restart_count,c.restart_limit_reached,to_char(c.last_restart_at,'YYYY-MM-DD HH24:MI:SS') AS last_restart_at,
 c.last_restart_type,c.domain_port_overrides,c.traefik_certificate_resolver,c.is_permanent_redirect_enabled,c.is_domain_removed`

const serviceDatabaseColumns = serviceChildColumns + `,c.public_port,c.is_public,c.custom_type,c.public_port_timeout,c.application_id`

func serviceChildrenQuery(app bool) sqltext.SQL {
	table, cols := sqltext.SQL("service_databases"), sqltext.SQL(serviceDatabaseColumns)
	if app {
		table, cols = "service_applications", serviceApplicationColumns
	}
	return `SELECT row_to_json(item) FROM (SELECT ` + cols + ` FROM ` + table + ` c
 JOIN services s ON c.service_id=s.id JOIN environments e ON s.environment_id=e.id
 JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND c.service_id=ANY($2::bigint[]) AND c.deleted_at IS NULL AND s.deleted_at IS NULL
 ORDER BY c.id) item`
}

var unsafeServiceImage = regexp.MustCompile(`<[^>]*>|[\x00-\x1f\x7f]`)

var serviceImageEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

// A legacy URL can include a port. A persisted port keyed by canonical
// URL takes precedence for editing, without changing the saved FQDN.
func editableServiceURL(fqdn string, overrides ServiceItem) any {
	if strings.TrimSpace(fqdn) == "" {
		return nil
	}
	urls := strings.Split(fqdn, ",")
	for i, raw := range urls {
		urls[i] = strings.TrimSpace(raw)
		if len(overrides) == 0 {
			continue
		}
		u, err := url.Parse(urls[i])
		if err != nil || u.Host == "" {
			continue
		}
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
		port := overrides[u.String()]
		var text string
		switch v := port.(type) {
		case string:
			text = v
		case json.Number:
			text = v.String()
		}
		if text != "" {
			u.Host += ":" + text
			urls[i] = u.String()
		}
	}
	return strings.Join(urls, ",")
}

func DecodeServiceItem(raw []byte) (ServiceItem, error) {
	var item ServiceItem
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	err := decoder.Decode(&item)
	return item, err
}

func LoadServiceChildren(ctx context.Context, db *sqltext.DB, team int64, ids []int64, app bool) (map[int64][]ServiceItem, error) {
	rows, err := db.QueryContext(ctx, serviceChildrenQuery(app), team, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := map[int64][]ServiceItem{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		item, err := DecodeServiceItem(raw)
		if err != nil {
			return nil, err
		}
		id, err := item["service_id"].(json.Number).Int64()
		if err != nil {
			return nil, err
		}
		if image, ok := item["image"].(string); ok {
			item["image"] = strings.TrimSpace(serviceImageEscape.Replace(unsafeServiceImage.ReplaceAllString(image, "")))
		}
		if app {
			for _, k := range []string{"domain_port_overrides", "noindex_domains"} {
				if s, ok := item[k].(string); ok {
					var obj any
					d := json.NewDecoder(strings.NewReader(s))
					d.UseNumber()
					if err := d.Decode(&obj); err != nil {
						return nil, err
					}
					item[k] = obj
				}
			}
			fqdn, _ := item["fqdn"].(string)
			overrides, _ := item["domain_port_overrides"].(ServiceItem)
			item["url"] = editableServiceURL(fqdn, overrides)
			delete(item, "domain_port_overrides")
		}
		items[id] = append(items[id], item)
	}
	return items, rows.Err()
}
