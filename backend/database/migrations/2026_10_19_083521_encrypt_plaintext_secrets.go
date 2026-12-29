package migrations

import (
	"context"
	"strings"

	"app/internal/phpvalue"

	"go.laravel.com/schema"
)

func encryptPlaintextSecrets(ctx context.Context) error {
	if err := schema.Alter(ctx, "gitlab_apps", func(table *schema.Blueprint) {
		table.Text("app_secret").Nullable().Change()
	}); err != nil {
		return err
	}
	return encryptSecrets(newRun(ctx))
}

func encryptSecrets(r *run) error {
	for _, table := range [][]string{
		{"github_apps", "client_secret", "webhook_secret"}, {"gitlab_apps", "app_secret"}, {"standalone_mariadbs", "mariadb_root_password"},
		{"standalone_mongodbs", "mongo_initdb_root_password"}, {"server_settings", "logdrain_custom_config"}, {"team_invitations", "link"},
	} {
		err := r.change(table[0], strings.Join(table[1:], " "), "", func(item row) changes {
			c := changes{}
			for _, column := range table[1:] {
				value := item.text(column)
				if !phpvalue.Filled(value) {
					continue
				}
				if _, encrypted := r.decrypt(value); !encrypted {
					c[column] = r.encrypt(value)
				} else if plain, serialized := r.variable(value); serialized && table[0] == "standalone_mongodbs" {
					// The old accessor saved encrypt($value), which serializes the value.
					c[column] = r.encrypt(plain)
				}
			}
			return c
		})
		if err != nil {
			return err
		}
	}
	return nil
}
