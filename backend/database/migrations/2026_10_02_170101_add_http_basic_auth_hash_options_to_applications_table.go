package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addHttpBasicAuthHashOptionsToApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("http_basic_auth_hash_algorithm").Default("bcrypt")
		table.SmallInteger("http_basic_auth_bcrypt_cost").Default(10)
		table.Integer("http_basic_auth_argon2id_memory_cost").Default(65536)
		table.SmallInteger("http_basic_auth_argon2id_time_cost").Default(4)
	})
}
