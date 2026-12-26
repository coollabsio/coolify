package auth

import (
	"database/sql"

	"app/internal/webauth"
)

// PersonalTeamName is Team::personalTeamName(), for the database migrations.
func PersonalTeamName(user string) string { return webauth.PersonalTeamName(user) }

// IdentityIssuer is OauthIdentityIssuer::forProvider(), for the database migrations. It is empty when PHP returns null.
func IdentityIssuer(provider string, base, tenant sql.NullString) string {
	if provider == "oidc" {
		return ""
	}
	return (&oauthProvider{name: provider, base: base, tenant: tenant}).issuer()
}
