package migrations

import "context"

func spreadDefaultAutoUpdateFrequency(ctx context.Context) error {
	return exec(ctx, `update "instance_settings" set "auto_update_frequency" = floor(random() * 60)::integer || ' 0 * * *' where "auto_update_frequency" = '0 0 * * *'`)
}
