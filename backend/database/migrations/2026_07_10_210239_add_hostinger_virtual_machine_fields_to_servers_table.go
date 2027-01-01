package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addHostingerVirtualMachineFieldsToServersTable(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.ForeignID("hostinger_virtual_machine_id").Nullable()
		table.String("hostinger_virtual_machine_status").Nullable()
	})
}
