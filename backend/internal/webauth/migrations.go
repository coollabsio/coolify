package webauth

import "database/sql"

// PersonalTeamName is Team::personalTeamName(), for the database migrations.
func PersonalTeamName(user string) string { return personalTeamName(user) }

// IdentityIssuer is OauthIdentityIssuer::forProvider(), for the database migrations. It is empty when PHP returns null.
func IdentityIssuer(provider string, base, tenant sql.NullString) string {
	if provider == "oidc" {
		return ""
	}
	return (&oauthProvider{name: provider, base: base, tenant: tenant}).issuer()
}
