package apiview

import (
	"context"

	"app/internal/redaction"
)

// DatabaseInternalURL is internal_db_url of a database for a caller that writes it into a variable, and not for a reader. kind is
// for example "postgresql". A database without a network address gives "".
func DatabaseInternalURL(ctx context.Context, db redaction.Queryer, kind string, id int64) (string, error) {
	rec := DatabaseRecord{ID: id}
	for _, e := range databaseEngines {
		if e.name == kind {
			rec.engine = e
		}
	}
	if kind == "sqlite" {
		return "", nil
	}
	var raw []byte
	if err := db.QueryRowContext(ctx, "SELECT uuid, to_jsonb(d) FROM "+rec.engine.table+" d WHERE id=$1", id).Scan(&rec.UUID, &raw); err != nil {
		return "", err
	}
	if err := decodeDatabase(raw, &rec.data); err != nil {
		return "", err
	}
	if err := rec.decrypt(); err != nil {
		return "", err
	}
	prefix, port, path, err := rec.address(func() (string, string, bool, error) {
		credentials, err := redaction.Load(ctx, db, rec.engine.model, id)
		if err != nil {
			return "", "", false, err
		}
		user, password, err := credentials.ServerConnection()
		return user, password, false, err
	})
	if err != nil || prefix == "" {
		return "", err
	}
	return prefix + rec.UUID + ":" + port + path, nil
}
