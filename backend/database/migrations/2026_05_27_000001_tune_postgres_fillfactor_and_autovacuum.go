package migrations

import "context"

func tunePostgresFillfactorAndAutovacuum(ctx context.Context) error {
	if err := exec(ctx, `ALTER TABLE applications SET (fillfactor = 70)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE servers SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE services SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE service_applications SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE service_databases SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE standalone_postgresqls SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE standalone_redis SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE standalone_mongodbs SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE standalone_mysqls SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE standalone_mariadbs SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE standalone_keydbs SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE standalone_dragonflies SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE standalone_clickhouses SET (fillfactor = 85)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE application_deployment_queues SET (fillfactor = 90)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE applications SET (autovacuum_vacuum_scale_factor = 0.05)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE servers SET (autovacuum_vacuum_scale_factor = 0.05)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE service_applications SET (autovacuum_vacuum_scale_factor = 0.05)`); err != nil {
		return err
	}
	if err := exec(ctx, `ALTER TABLE service_databases SET (autovacuum_vacuum_scale_factor = 0.05)`); err != nil {
		return err
	}
	return exec(ctx, `ALTER TABLE standalone_postgresqls SET (autovacuum_vacuum_scale_factor = 0.05)`)
}
