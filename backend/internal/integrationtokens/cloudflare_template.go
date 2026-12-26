package integrationtokens

import (
	"net/url"
	"strings"
)

// CloudflareTemplate is IntegrationToken::cloudflareTokenTemplateUrl().
func CloudflareTemplate(tunnel bool) string {
	permissions, name := `[{"key":"dns","type":"edit"},{"key":"zone","type":"read"}]`, "Coolify DNS Management"
	if tunnel {
		// argotunnel is the key of Cloudflare for the "Cloudflare Tunnel" permission group.
		permissions, name = `[{"key":"dns","type":"edit"},{"key":"zone","type":"read"},{"key":"argotunnel","type":"edit"}]`, "Coolify DNS and Tunnel Management"
	}
	escape := func(text string) string { return strings.ReplaceAll(url.QueryEscape(text), "+", "%20") }
	return "https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=" + escape(permissions) + "&accountId=%2A&zoneId=all&name=" + escape(name) + "&ref=coolify.io"
}
