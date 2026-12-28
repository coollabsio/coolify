package migrations

import "context"

func encryptApplicationDeploymentConfigurationColumns(ctx context.Context) error {
	if err := exec(ctx, `ALTER TABLE application_deployment_queues ALTER COLUMN configuration_snapshot TYPE text USING configuration_snapshot::text`); err != nil {
		return err
	}
	return exec(ctx, `ALTER TABLE application_deployment_queues ALTER COLUMN configuration_diff TYPE text USING configuration_diff::text`)
}
