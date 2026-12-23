package backups

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"app/internal/remote"
	"app/internal/stopping"
)

// loadServer returns nil when the server is gone.
func loadServer(ctx context.Context, db *sql.DB, id int64) (*remote.Server, error) {
	server, err := remote.LoadServer(ctx, db, id)
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil, nil
	}
	return server, err
}

// serverOf returns the server of the destination of a resource, or nil. from
// selects the row with the alias r.
func serverOf(ctx context.Context, db *sql.DB, from string, args ...any) (*int64, error) {
	var id sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT s.id FROM `+from+`
		LEFT JOIN standalone_dockers d ON d.id = r.destination_id AND r.destination_type = 'App\Models\StandaloneDocker'
		LEFT JOIN swarm_dockers w ON w.id = r.destination_id AND r.destination_type = 'App\Models\SwarmDocker'
		LEFT JOIN servers s ON s.id = COALESCE(d.server_id, w.server_id) AND s.deleted_at IS NULL LIMIT 1`, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !id.Valid {
		return nil, nil
	}
	return &id.Int64, err
}

// databaseServer is ScheduledDatabaseBackup::server().
func databaseServer(ctx context.Context, db *sql.DB, class string, id int64) (*int64, error) {
	model := strings.TrimPrefix(class, `App\Models\`)
	if model == "ServiceDatabase" {
		// owner() is the service, or the application of a Compose deployment.
		return serverOf(ctx, db, `(SELECT COALESCE(s.destination_id, a.destination_id) AS destination_id, COALESCE(s.destination_type, a.destination_type) AS destination_type
			FROM service_databases x LEFT JOIN services s ON s.id = x.service_id AND s.deleted_at IS NULL
			LEFT JOIN applications a ON a.id = x.application_id AND a.deleted_at IS NULL WHERE x.id = $1 AND x.deleted_at IS NULL) r`, id)
	}
	table, ok := stopping.Tables[model]
	if !ok {
		return nil, nil
	}
	return serverOf(ctx, db, `(SELECT destination_id, destination_type FROM `+table+` WHERE id = $1 AND deleted_at IS NULL) r`, id)
}

// volumeServer is ScheduledVolumeBackup::server().
func volumeServer(ctx context.Context, db *sql.DB, class string, id int64) (*int64, error) {
	storage := map[string]string{`App\Models\LocalPersistentVolume`: "local_persistent_volumes", `App\Models\LocalFileVolume`: "local_file_volumes"}[class]
	if storage == "" {
		return nil, nil
	}
	var kind sql.NullString
	var resource sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT resource_type, resource_id FROM `+storage+` WHERE id = $1`, id).Scan(&kind, &resource)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (!kind.Valid || !resource.Valid) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	model := strings.TrimPrefix(kind.String, `App\Models\`)
	part := map[string]string{"ServiceApplication": "service_applications", "ServiceDatabase": "service_databases"}[model]
	if part == "" {
		return databaseServer(ctx, db, kind.String, resource.Int64)
	}
	var server sql.NullInt64
	// Service::server() is the server of the service itself, not of its destination.
	err = db.QueryRowContext(ctx, `SELECT v.id FROM `+part+` x JOIN services s ON s.id = x.service_id AND s.deleted_at IS NULL JOIN servers v ON v.id = s.server_id AND v.deleted_at IS NULL
		WHERE x.id = $1 AND x.deleted_at IS NULL`, resource.Int64).Scan(&server)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !server.Valid {
		return nil, nil
	}
	return &server.Int64, err
}
