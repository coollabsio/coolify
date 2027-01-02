package integrationtokens

import (
	"app/internal/phpvalue"
)

// CloudflareTemplate is IntegrationToken::cloudflareTokenTemplateUrl().
func CloudflareTemplate(tunnel bool) string {
	permissions, name := `[{"key":"dns","type":"edit"},{"key":"zone","type":"read"}]`, "Coolify DNS Management"
	if tunnel {
		// argotunnel is the key of Cloudflare for the "Cloudflare Tunnel" permission group.
		permissions, name = `[{"key":"dns","type":"edit"},{"key":"zone","type":"read"},{"key":"argotunnel","type":"edit"}]`, "Coolify DNS and Tunnel Management"
	}
	return "https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=" + phpvalue.RawURLEncode(permissions) + "&accountId=%2A&zoneId=all&name=" + phpvalue.RawURLEncode(name) + "&ref=coolify.io"
}
