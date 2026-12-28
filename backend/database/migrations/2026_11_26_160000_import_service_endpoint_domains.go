package migrations

import (
	"context"

	"app/internal/compose"
	"app/internal/composestore"

	"go.laravel.com/schema"
)

func importServiceEndpointDomains(ctx context.Context) error {
	return importEndpoints(newRun(ctx))
}

// importEndpoints takes over the domains of the services with more than one public port, once.
func importEndpoints(r *run) error {
	// The models of today save this column, which a later migration adds. The PHP file fails here for each service with
	// only a line in the log, so the column is there while this migration runs.
	exists, err := schema.HasColumn(r.ctx, "service_applications", "is_domain_removed")
	if err != nil {
		return err
	}
	if !exists {
		if err := r.exec("ALTER TABLE service_applications ADD COLUMN is_domain_removed boolean NOT NULL DEFAULT false"); err != nil {
			return err
		}
	}
	if err := importServices(r); err != nil || exists {
		return err
	}
	return r.exec("ALTER TABLE service_applications DROP COLUMN is_domain_removed")
}

func importServices(r *run) error {
	u, err := r.unit()
	if err != nil {
		return err
	}
	list, err := r.rows(`SELECT a.id, a.service_id FROM service_applications a JOIN services s ON s.id = a.service_id
		WHERE a.domain_endpoints IS NULL AND a.deleted_at IS NULL AND s.deleted_at IS NULL AND substring(s.compose_parsing_version FROM '^[0-9]+')::integer >= 3 AND (
			split_part(a.image, ':', 1) = ANY($1) OR s.docker_compose_raw LIKE '%SERVICE_URL_%' OR s.docker_compose_raw LIKE '%SERVICE_FQDN_%'
		) ORDER BY a.id`, compose.EndpointImages())
	if err != nil {
		return err
	}
	for _, item := range list {
		err := u.Savepoint(func() error {
			service, err := u.Load("service", "id=$1", item.text("service_id"))
			if err != nil || service == nil {
				return err
			}
			application, err := u.Load("service_application", "id=$1", item.text("id"))
			if err != nil || application == nil {
				return err
			}
			return composestore.ImportEndpoints(u, service, application)
		})
		if r.ctx.Err() != nil {
			return r.ctx.Err()
		}
		if err != nil {
			r.Log("Could not import the endpoint domains of service application %s: %v", item.text("id"), err)
		}
	}
	return nil
}
