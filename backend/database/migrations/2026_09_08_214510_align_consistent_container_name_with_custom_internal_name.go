package migrations

import "context"

func alignConsistentContainerNameWithCustomInternalName(ctx context.Context) error {
	return exec(ctx, `update "application_settings" set "is_consistent_container_name_enabled" = true where "custom_internal_name" is not null and "custom_internal_name" != '' and "is_consistent_container_name_enabled" = false`)
}
