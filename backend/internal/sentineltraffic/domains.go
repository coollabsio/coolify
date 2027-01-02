package sentineltraffic

import (
	"context"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/phpvalue"
	"app/internal/sqltext"
)

// AddDomains gives the path rows of the captures the domain of their Sentinel key. id and uuid name the service, or the
// application, that the captures belong to.
func AddDomains(ctx context.Context, db *sqltext.DB, service bool, id int64, uuid string, captures []Capture) error {
	domains, err := domainsOf(ctx, db, service, id, uuid)
	if err != nil {
		return err
	}
	for i := range captures {
		captures[i].Domains = map[string]string{}
		for _, row := range captures[i].Paths {
			if domain := domains.of(row.App); domain != "" {
				captures[i].Domains[row.App] = domain
			}
		}
	}
	return nil
}

// resourceDomains finds the domain behind a Sentinel key. It ports TrafficResource::domainForKey().
type resourceDomains struct {
	uuid, primary string
	parts         []namedDomains // Compose services of an application, or the parts of a service.
	previews      map[int64]previewDomains
}

type namedDomains struct{ name, domains string }

type previewDomains struct {
	domains string
	parts   []namedDomains
}

func domainsOf(ctx context.Context, db *sqltext.DB, service bool, id int64, uuid string) (*resourceDomains, error) {
	out := &resourceDomains{uuid: uuid, previews: map[int64]previewDomains{}}
	statement := sqltext.SQL("SELECT pull_request_id,COALESCE(fqdn,''),COALESCE(docker_compose_domains,'') FROM application_previews WHERE application_id=$1 AND deleted_at IS NULL ORDER BY id DESC")
	if service {
		statement = "SELECT 0,name,COALESCE(fqdn,'') FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL ORDER BY id"
	} else {
		var domains, composed string
		if err := db.QueryRowContext(ctx, "SELECT COALESCE(fqdn,''),COALESCE(docker_compose_domains,'') FROM applications WHERE id=$1", id).Scan(&domains, &composed); err != nil {
			return nil, err
		}
		out.primary, out.parts = hostOfFirst(domains), composeDomains(composed)
	}
	rows, err := db.QueryContext(ctx, statement, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pullRequest int64
		var first, second string
		if err := rows.Scan(&pullRequest, &first, &second); err != nil {
			return nil, err
		}
		if service {
			out.parts = append(out.parts, namedDomains{first, second})
		} else {
			out.previews[pullRequest] = previewDomains{first, composeDomains(second)}
		}
	}
	for _, part := range out.parts {
		if out.primary == "" {
			out.primary = hostOfFirst(part.domains)
		}
	}
	return out, rows.Err()
}

var previewKey = regexp.MustCompile(`\A(?:pr-)?(\d+)(?:-(.+))?\z`)

func (d *resourceDomains) of(key string) string {
	suffix, own := strings.CutPrefix(key, d.uuid+"-")
	if !own {
		return d.primary
	}
	if match := previewKey.FindStringSubmatch(suffix); match != nil {
		if preview, ok := d.previews[apiwrite.Int(match[1])]; ok {
			host := hostOfFirst(preview.domains)
			if match[2] != "" {
				host = hostOfPart(preview.parts, match[2])
			}
			if host != "" {
				return host
			}
		}
	}
	if host := hostOfPart(d.parts, suffix); host != "" {
		return host
	}
	return d.primary
}

func hostOfPart(parts []namedDomains, name string) string {
	for _, part := range parts {
		if part.name != "" && (name == part.name || name == compose.RouterName(part.name)) {
			return hostOfFirst(part.domains)
		}
	}
	return ""
}

func composeDomains(text string) (out []namedDomains) {
	decoded, _ := apiwrite.Decode([]byte(text))
	services, _ := decoded.(*apiwrite.Map)
	for _, name := range services.Keys() {
		if domains, ok := services.Child(name).Get("domain").(string); ok && phpvalue.Trim(domains) != "" {
			out = append(out, namedDomains{name, domains})
		}
	}
	return out
}

func hostOfFirst(domains string) string {
	first, _, _ := strings.Cut(domains, ",")
	address, ok := phpvalue.ParseURL(phpvalue.Trim(first))
	if !ok || address.Host == "0" {
		return ""
	}
	return address.Host
}
