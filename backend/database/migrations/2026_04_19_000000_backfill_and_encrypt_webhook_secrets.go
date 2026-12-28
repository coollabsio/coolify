package migrations

import (
	"context"
	"crypto/rand"
	"strings"

	"go.laravel.com/schema"
)

func backfillAndEncryptWebhookSecrets(ctx context.Context) error {
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("manual_webhook_secret_github").Nullable().Change()
		table.Text("manual_webhook_secret_gitlab").Nullable().Change()
		table.Text("manual_webhook_secret_bitbucket").Nullable().Change()
		table.Text("manual_webhook_secret_gitea").Nullable().Change()
	}); err != nil {
		return err
	}
	return fillWebhookSecrets(newRun(ctx))
}

func fillWebhookSecrets(r *run) error {
	columns := []string{"manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea"}
	return r.change("applications", strings.Join(columns, " "), "", func(application row) changes {
		c := changes{}
		for _, column := range columns {
			if !application.truthy(column) {
				c[column] = r.encrypt(rand.Text() + rand.Text()[:14]) // 40 characters, as before
			} else if _, encrypted := r.decrypt(application.text(column)); !encrypted {
				c[column] = r.encrypt(application.text(column))
			}
		}
		return c
	})
}
