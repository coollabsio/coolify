package migrations

import "context"

func removeWronglyCreatedEnvs(ctx context.Context) error {
	return exec(ctx, `delete from "environment_variables" where "resourceable_id" is null`)
}
