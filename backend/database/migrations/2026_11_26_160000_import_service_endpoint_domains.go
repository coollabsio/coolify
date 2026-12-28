package migrations

import (
	"context"

	"app/internal/compose"
	"app/internal/composestore"

	"go.laravel.com/schema"
)

func importServiceEndpointDomains(ctx context.Context) error {
	// An upgrade imports domains after the removal flag is available.
	exists, err := schema.HasColumn(ctx, "service_applications", "is_domain_removed")
	if err != nil || !exists {
		return err
	}
	return importServices(newRun(ctx))
}

func importServices(r *run) error {
	list, err := r.rows(`SELECT a.id, a.service_id FROM service_applications a JOIN services s ON s.id = a.service_id
		WHERE a.domain_endpoints IS NULL AND a.deleted_at IS NULL AND s.deleted_at IS NULL AND substring(s.compose_parsing_version FROM '^[0-9]+')::integer >= 3 AND (
			split_part(a.image, ':', 1) = ANY($1) OR s.docker_compose_raw LIKE '%SERVICE_URL_%' OR s.docker_compose_raw LIKE '%SERVICE_FQDN_%'
		) ORDER BY a.id`, compose.EndpointImages())
	if err != nil || len(list) == 0 {
		return err
	}
	u, err := r.unit()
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
