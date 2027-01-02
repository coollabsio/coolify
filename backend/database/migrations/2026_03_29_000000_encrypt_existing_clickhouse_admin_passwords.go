package migrations

import "context"

func encryptExistingClickhouseAdminPasswords(ctx context.Context) error {
	r := newRun(ctx)
	return r.encryptPlain("standalone_clickhouses", "clickhouse_admin_password")
}
