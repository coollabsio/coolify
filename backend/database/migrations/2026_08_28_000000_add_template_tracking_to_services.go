package migrations

import (
	"context"

	"app/internal/compose"
	"app/internal/composestore"

	"go.laravel.com/schema"
)

func addTemplateTrackingToServices(ctx context.Context) error {
	if err := schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.String("template_reference_hash").Nullable()
		table.String("template_dismissed_hash").Nullable()
	}); err != nil {
		return err
	}
	return trackTemplates(newRun(ctx))
}

// trackTemplates marks the services as up to date, so that only later changes of a template show the update.
func trackTemplates(r *run) error {
	u, err := r.unit()
	if err != nil {
		return err
	}
	templates, err := composestore.Templates(u)
	if err != nil {
		return err
	}
	types, err := r.rows("SELECT DISTINCT service_type FROM services WHERE service_type IS NOT NULL")
	if err != nil {
		return err
	}
	for _, service := range types {
		template := templates[service.text("service_type")]
		if template == nil || template.Compose == "" {
			continue
		}
		err := r.exec("UPDATE services SET template_reference_hash = $1, updated_at = "+timeSQL+" WHERE service_type = $2 AND template_reference_hash IS NULL AND deleted_at IS NULL",
			compose.Fingerprint(template.Compose), service.text("service_type"))
		if err != nil {
			return err
		}
	}
	return nil
}
