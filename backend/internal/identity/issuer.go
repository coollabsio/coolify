package identity

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"app/internal/phpvalue"
)

// Issuer is OauthIdentityIssuer: the same user id at another instance of a provider is another user.
func Issuer(provider, base, tenant string) string {
	switch provider {
	case "gitlab":
		if phpvalue.Trim(base) == "" {
			return "https://gitlab.com"
		}
		return normalizeBaseURL(base)
	case "authentik", "clerk", "zitadel":
		return normalizeBaseURL(base)
	case "azure":
		tenant = phpvalue.ASCIILower(phpvalue.Trim(tenant))
		if tenant == "" || slices.Contains([]string{"common", "organizations", "consumers"}, tenant) {
			return "azure"
		}
		return tenant
	}
	return provider
}

func normalizeBaseURL(address string) string {
	address = phpvalue.Trim(address)
	if address == "" {
		return ""
	}
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, ok := phpvalue.ParseURL(address)
	if !ok || !phpvalue.Filled(u.Host) || !phpvalue.Filled(u.Scheme) {
		return ""
	}
	scheme, port := phpvalue.ASCIILower(u.Scheme), ""
	if u.Port != 0 && !(scheme == "https" && u.Port == 443) && !(scheme == "http" && u.Port == 80) {
		port = fmt.Sprintf(":%d", u.Port)
	}
	return scheme + "://" + phpvalue.ASCIILower(u.Host) + port + strings.TrimRight(u.Path, "/")
}

// IdentityIssuer is OauthIdentityIssuer::forProvider(), for the database migrations. It is empty when PHP returns null.
func IdentityIssuer(provider string, base, tenant sql.NullString) string {
	if provider == "oidc" {
		return ""
	}
	return Issuer(provider, base.String, tenant.String)
}
