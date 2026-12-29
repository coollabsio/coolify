package migrations

import "context"

func addPushServerUpdateJobIndexes(ctx context.Context) error {
	if err := exec(ctx, `CREATE INDEX IF NOT EXISTS swarm_dockers_server_id_index ON swarm_dockers (server_id)`); err != nil {
		return err
	}
	if err := exec(ctx, `CREATE INDEX IF NOT EXISTS services_server_id_index ON services (server_id)`); err != nil {
		return err
	}
	if err := exec(ctx, `CREATE INDEX IF NOT EXISTS application_previews_application_id_index ON application_previews (application_id)`); err != nil {
		return err
	}
	if err := exec(ctx, `CREATE INDEX IF NOT EXISTS service_applications_service_id_index ON service_applications (service_id)`); err != nil {
		return err
	}
	if err := exec(ctx, `CREATE INDEX IF NOT EXISTS service_databases_service_id_index ON service_databases (service_id)`); err != nil {
		return err
	}
	return exec(ctx, `CREATE INDEX IF NOT EXISTS servers_sentinel_updated_at_index ON servers (sentinel_updated_at)`)
}
