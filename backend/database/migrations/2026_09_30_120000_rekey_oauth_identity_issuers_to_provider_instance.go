package migrations

import (
	"context"

	"app/internal/identity"
)

func rekeyOauthIdentityIssuersToProviderInstance(ctx context.Context) error {
	return rekeyIdentities(newRun(ctx))
}

func rekeyIdentities(r *run) error {
	settings, err := r.rows("SELECT DISTINCT ON (provider) provider, base_url, tenant FROM oauth_settings WHERE provider != 'oidc' ORDER BY provider, id")
	if err != nil {
		return err
	}
	for _, setting := range settings {
		provider := setting.text("provider")
		issuer := identity.IdentityIssuer(provider, setting["base_url"], setting["tenant"])
		if issuer == "" || issuer == provider {
			continue
		}
		if err := r.exec("UPDATE oauth_identities SET issuer = $1 WHERE provider = $2 AND issuer = $2", issuer, provider); err != nil {
			return err
		}
	}
	return nil
}
