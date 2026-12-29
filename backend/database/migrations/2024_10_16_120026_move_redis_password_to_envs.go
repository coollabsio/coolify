package migrations

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/phpserialize"

	"go.laravel.com/schema"
)

func moveRedisPasswordToEnvs(ctx context.Context) error {
	if err := moveRedisPasswords(newRun(ctx)); err != nil {
		return err
	}
	return schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.DropColumn("redis_password")
	})
}

// moveRedisPasswords does what the releases of that time did. The PHP file of today fails here without a message for the
// user, because its model has columns that a later migration adds, and leaves the password in the old column.
func moveRedisPasswords(r *run) error {
	return r.each("standalone_redis", "redis_password", "deleted_at IS NULL", func(list []row) error {
		for _, database := range list {
			for _, variable := range [][2]string{{"REDIS_PASSWORD", database.text("redis_password")}, {"REDIS_USERNAME", "default"}} {
				uuid, err := apiwrite.NewPublicID()
				if err != nil {
					return err
				}
				err = r.exec(`INSERT INTO environment_variables (uuid, standalone_redis_id, key, value, version, created_at, updated_at)
					VALUES ($1, $2::bigint, $3, $4, '4.0.0-beta.361', `+timeSQL+`, `+timeSQL+`)`,
					uuid, database.text("id"), variable[0], r.encrypt(phpserialize.Text(variable[1]).Encode()))
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}
