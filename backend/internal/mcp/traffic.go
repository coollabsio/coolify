package mcp

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"app/internal/apimetrics"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/sentineltraffic"
)

func init() { register("get_traffic_analytics", "read", trafficAnalytics) }

func trafficAnalytics(c *call) (*response, error) {
	kind, _ := c.args.Get("resource").(string)
	if !slices.Contains([]string{"application", "service"}, kind) {
		return c.fail("resource must be one of: application, service.")
	}
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	span := any("24h")
	if c.args.Has("range") {
		span = c.args.Get("range")
	}
	window, _ := span.(string)
	if !slices.Contains([]string{"24h", "7d", "30d"}, window) {
		return c.fail("range must be one of: 24h, 7d, 30d.")
	}
	found, refused, err := c.resource(kind)
	if refused != nil || err != nil {
		return refused, err
	}
	server, _, err := c.logServer(logSource{owner: found})
	if err != nil {
		return nil, err
	}
	var settings fields
	if server != nil {
		if settings, err = c.one("SELECT is_traffic_analytics_enabled,traffic_ip_mode FROM server_settings WHERE server_id=$1", server.ID); err != nil {
			return nil, err
		}
	}
	if settings == nil || settings.Get("is_traffic_analytics_enabled") != true {
		return c.fail("Traffic analytics is not enabled for the server of this resource. Enable traffic analytics in the server settings first.", "resource_uuid", uuid)
	}
	env, err := c.environment()
	if err != nil {
		return nil, err
	}
	client := &sentineltraffic.Client{Env: env, Server: server, UUID: found.uuid, Range: window, Sensitive: c.p.Sensitive, IPMode: apiwrite.String(settings.Get("traffic_ip_mode"))}
	captures, err := client.Collect(c.ctx)
	if err != nil {
		c.s.report(err)
		return c.fail("Failed to fetch traffic analytics from Sentinel.", "resource_uuid", uuid)
	}
	domains, err := c.trafficDomains(found)
	if err != nil {
		return nil, err
	}
	for i := range captures {
		captures[i].Domains = map[string]string{}
		for _, row := range captures[i].Paths {
			if domain := domains.of(row.App); domain != "" {
				captures[i].Domains[row.App] = domain
			}
		}
	}
	report, err := apiwrite.Encode(apimetrics.Format(window, c.p.Sensitive, captures))
	if err != nil {
		return nil, err
	}
	decoded, err := apiwrite.Decode(report)
	if err != nil {
		return nil, err
	}
	payload := m("resource", kind, "uuid", found.uuid, "name", found.name)
	for _, key := range decoded.(fields).Keys() {
		payload.Set(key, decoded.(fields).Get(key))
	}
	return c.success(c.respond(payload, nil, nil), "resource_uuid", uuid, "range", window)
}

// trafficDomains finds the domain behind a Sentinel key. It ports TrafficResource::domainForKey().
type trafficDomains struct {
	uuid, primary string
	parts         []namedDomains // Compose services of an application, or the parts of a service.
	previews      map[int64]previewDomains
}

type namedDomains struct{ name, domains string }

type previewDomains struct {
	domains string
	parts   []namedDomains
}

func (c *call) trafficDomains(found *row) (*trafficDomains, error) {
	out := &trafficDomains{uuid: found.uuid, previews: map[int64]previewDomains{}}
	if found.kind == "service" {
		rows, err := c.query("SELECT name,fqdn FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL ORDER BY id", found.id)
		if err != nil {
			return nil, err
		}
		for _, item := range rows {
			row := item.(fields)
			part := namedDomains{apiwrite.String(row.Get("name")), apiwrite.String(row.Get("fqdn"))}
			out.parts = append(out.parts, part)
			if out.primary == "" {
				out.primary = hostOfFirst(part.domains)
			}
		}
		return out, nil
	}
	app, err := c.one("SELECT fqdn,docker_compose_domains FROM applications WHERE id=$1", found.id)
	if err != nil {
		return nil, err
	}
	out.parts = composeDomains(app.Get("docker_compose_domains"))
	out.primary = hostOfFirst(apiwrite.String(app.Get("fqdn")))
	for _, part := range out.parts {
		if out.primary == "" {
			out.primary = hostOfFirst(part.domains)
		}
	}
	previews, err := c.query("SELECT pull_request_id,fqdn,docker_compose_domains FROM application_previews WHERE application_id=$1 AND deleted_at IS NULL ORDER BY id DESC", found.id)
	if err != nil {
		return nil, err
	}
	for _, item := range previews {
		preview := item.(fields)
		out.previews[intOf(preview.Get("pull_request_id"))] = previewDomains{apiwrite.String(preview.Get("fqdn")), composeDomains(preview.Get("docker_compose_domains"))}
	}
	return out, nil
}

var previewKey = regexp.MustCompile(`\A(?:pr-)?(\d+)(?:-(.+))?\z`)

func (d *trafficDomains) of(key string) string {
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

func composeDomains(value any) (out []namedDomains) {
	decoded, _ := apiwrite.Decode([]byte(apiwrite.String(value)))
	services, _ := decoded.(fields)
	for _, name := range services.Keys() {
		config, _ := services.Get(name).(fields)
		if domain, ok := config.Get("domain").(string); ok && strings.TrimSpace(domain) != "" {
			out = append(out, namedDomains{name, domain})
		}
	}
	return out
}

func hostOfFirst(domains string) string {
	first, _, _ := strings.Cut(domains, ",")
	address, err := url.Parse(strings.TrimSpace(first))
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(address.Host, ":"+address.Port())
}
