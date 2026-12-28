package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTraefikCertificateResolverToApplicationAndServiceSettings(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.String("traefik_certificate_resolver").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.String("traefik_certificate_resolver").Nullable()
	})
}
