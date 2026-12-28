package mcp

import (
	"slices"

	"app/internal/apiwrite"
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
	if err := sentineltraffic.AddDomains(c.ctx, c.s.DB, found.kind == "service", found.id, found.uuid, captures); err != nil {
		return nil, err
	}
	report, err := apiwrite.Encode(sentineltraffic.Format(window, c.p.Sensitive, captures))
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
