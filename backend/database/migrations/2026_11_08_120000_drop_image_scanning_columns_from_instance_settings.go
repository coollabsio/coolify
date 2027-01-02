package migrations

import "context"

func dropImageScanningColumnsFromInstanceSettings(ctx context.Context) error {
	if err := exec(ctx, `alter table "instance_settings" drop column if exists "is_image_scanning_allowed"`); err != nil {
		return err
	}
	return exec(ctx, `alter table "instance_settings" drop column if exists "image_scan_db_url"`)
}
