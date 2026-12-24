package backups

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/compose"
	"app/internal/handoff"
	"app/internal/live"
	notices "app/internal/notify"
	"app/internal/remote"
	"app/internal/schedule"
	"app/internal/stopping"
)

const defaultTimeout = 3600

var errNoDatabase = errors.New(`Attempt to read property "destination" on null`)

// databaseSchedule is a ScheduledDatabaseBackup.
type databaseSchedule struct {
	*live.Deps
	id, databaseID                         int64
	uuid, model                            string // model is the class name of the database.
	team, storage                          sql.NullInt64
	enabled, saveS3, disableLocal, dumpAll bool
	databases                              sql.NullString
	timeout                                int64 // Seconds.
	local, remote                          limits
}

func databaseArgs(raw json.RawMessage) (id int64, due occurrence, err error) {
	var args struct {
		Backup handoff.ModelRef
		occurrence
	}
	err = json.Unmarshal(raw, &args)
	return args.Backup.ID, args.occurrence, err
}

func loadDatabaseSchedule(ctx context.Context, d *live.Deps, id int64) (*databaseSchedule, error) {
	b := &databaseSchedule{Deps: d, id: id}
	var class string
	err := d.DB.QueryRowContext(ctx, `SELECT uuid, team_id, enabled, save_s3, COALESCE(disable_local_backup, false), dump_all, databases_to_backup, COALESCE(timeout, $2::bigint), s3_storage_id, database_type, database_id,
			COALESCE(database_backup_retention_amount_locally, 0), COALESCE(database_backup_retention_days_locally, 0), COALESCE(database_backup_retention_max_storage_locally, 0)::float8,
			COALESCE(database_backup_retention_amount_s3, 0), COALESCE(database_backup_retention_days_s3, 0), COALESCE(database_backup_retention_max_storage_s3, 0)::float8
		FROM scheduled_database_backups WHERE id = $1`, id, defaultTimeout).
		Scan(&b.uuid, &b.team, &b.enabled, &b.saveS3, &b.disableLocal, &b.dumpAll, &b.databases, &b.timeout, &b.storage, &class, &b.databaseID,
			&b.local.amount, &b.local.days, &b.local.gigabytes, &b.remote.amount, &b.remote.days, &b.remote.gigabytes)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, live.ErrMissingModel
	}
	b.model = strings.TrimPrefix(class, `App\Models\`)
	return b, err
}

// instance reports the database of Coolify itself.
func (b *databaseSchedule) instance() bool {
	return b.model == "StandalonePostgresql" && b.databaseID == 0
}

// place is where a resource runs. Its zero values mean that a parent is gone.
type place struct {
	class, uuid, name    string
	server               *int64 // The server of the destination.
	ownServer            *int64 // server_id of a service.
	network              *string
	project, environment sql.NullString
}

func loadPlace(ctx context.Context, db *sql.DB, class, table string, id int64) (*place, error) {
	p := &place{class: class}
	own := "NULL::bigint"
	if class == "Service" {
		own = "r.server_id"
	}
	err := db.QueryRowContext(ctx, `SELECT r.uuid, r.name, s.id, o.id, COALESCE(d.network, w.network), j.uuid, e.uuid FROM `+table+` r
		LEFT JOIN standalone_dockers d ON d.id = r.destination_id AND r.destination_type = 'App\Models\StandaloneDocker'
		LEFT JOIN swarm_dockers w ON w.id = r.destination_id AND r.destination_type = 'App\Models\SwarmDocker'
		LEFT JOIN servers s ON s.id = COALESCE(d.server_id, w.server_id) AND s.deleted_at IS NULL
		LEFT JOIN servers o ON o.id = `+own+` AND o.deleted_at IS NULL
		LEFT JOIN environments e ON e.id = r.environment_id LEFT JOIN projects j ON j.id = e.project_id
		WHERE r.id = $1 AND r.deleted_at IS NULL`, id).Scan(&p.uuid, &p.name, &p.server, &p.ownServer, &p.network, &p.project, &p.environment)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

// link is the URL of the page of the resource, or empty.
func (p *place) link() string {
	if p == nil || p.project.String == "" {
		return ""
	}
	kind := "database"
	if p.class == "Service" || p.class == "Application" {
		kind = strings.ToLower(p.class)
	}
	return notices.AppURL() + "/project/" + p.project.String + "/environment/" + p.environment.String + "/" + kind + "/" + p.uuid
}

// source is the database that a schedule backs up.
type source struct {
	*apiwrite.Record
	kind   string // databaseType(), for example standalone-postgresql.
	parent *place // The service or the application of a ServiceDatabase, else the database itself.
	server *int64
}

func (s *source) ofApplication() bool { return s.Raw("application_id") != nil }

// source returns nil when the database is gone.
func (b *databaseSchedule) source(ctx context.Context) (*source, error) {
	service := b.model == "ServiceDatabase"
	kind := "service_database"
	table := "service_databases"
	if !service {
		if table = stopping.Tables[b.model]; table == "" || !strings.HasPrefix(b.model, "Standalone") {
			return nil, nil
		}
		kind = "standalone_" + strings.ToLower(strings.TrimPrefix(b.model, "Standalone"))
	}
	s := &source{}
	if err := b.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		s.Record, err = u.Load(kind, "id = $1 AND deleted_at IS NULL", b.databaseID)
		return err
	}); err != nil || s.Record == nil {
		return nil, err
	}
	var err error
	if !service {
		s.kind = strings.ReplaceAll(kind, "_", "-")
		if s.parent, err = loadPlace(ctx, b.DB, b.model, table, b.databaseID); err == nil && s.parent != nil {
			s.server = s.parent.server
		}
		return s, err
	}
	if custom := s.Text("custom_type"); schedule.Filled(custom) {
		s.kind = "standalone-" + custom
	} else {
		s.kind = compose.DatabaseTypeOfImage(s.Text("image"))
	}
	if s.ofApplication() {
		if s.parent, err = loadPlace(ctx, b.DB, "Application", "applications", apiwrite.Int(s.Raw("application_id"))); err == nil && s.parent != nil {
			s.server = s.parent.server
		}
	} else if s.parent, err = loadPlace(ctx, b.DB, "Service", "services", apiwrite.Int(s.Raw("service_id"))); err == nil && s.parent != nil {
		s.server = s.parent.ownServer
	}
	return s, err
}

// engine is the kind of dump. It is empty when Coolify cannot back up the database.
func (b *databaseSchedule) engine(s *source) string {
	for _, engine := range []string{"postgres", "mongo", "mysql", "mariadb"} {
		if strings.Contains(s.kind, engine) {
			return engine
		}
	}
	switch b.model {
	case "StandaloneClickhouse", "StandaloneInfluxdb", "StandaloneSqlite":
		return strings.ToLower(strings.TrimPrefix(b.model, "Standalone"))
	}
	if strings.Contains(s.kind, "cassandra") {
		return "cassandra"
	}
	return ""
}

const redactionFailed = "[LOG SUPPRESSED: REDACTION FAILED]"

// storageSecrets are the keys of every storage of a schedule. ok is false when they cannot be read.
func storageSecrets(ctx context.Context, d *live.Deps, kind backupstorage.Kind, id int64) (secrets []string, ok bool) {
	storages, err := backupstorage.Load(ctx, d, "id", `id = (SELECT s3_storage_id FROM `+kind.Schedules+` WHERE id = $1) OR id IN (SELECT s3_storage_id FROM `+kind.Destinations+` WHERE `+kind.DestinationID+` = $1)`, id)
	if err != nil {
		return nil, false
	}
	for _, s := range storages {
		if s.Unreadable {
			return nil, false
		}
		secrets = append(secrets, s.Key, s.Secret)
	}
	return secrets, true
}

func redactLocked(text string, secrets []string) string {
	var locked []string
	for _, secret := range secrets {
		if secret != "" {
			locked = append(locked, secret)
		}
	}
	return remote.Redact(text, nil, locked)
}

// redact hides the passwords of the database and the keys of the storages. more has passwords from the container.
func (b *databaseSchedule) redact(ctx context.Context, s *source, text string, more ...string) string {
	secrets, ok := storageSecrets(ctx, b.Deps, backupstorage.Database, b.id)
	if !ok {
		return redactionFailed
	}
	secrets = append(secrets, more...)
	if s != nil {
		for _, field := range s.Fields() {
			if strings.Contains(field, "password") && s.Raw(field) != nil {
				value := s.Get(field)
				if value == nil {
					return redactionFailed // The value cannot be decrypted.
				}
				if password, ok := value.(string); ok {
					secrets = append(secrets, password)
				}
			}
		}
	}
	return redactLocked(text, secrets)
}

// timeoutError names the timeout that the user sets, not the seconds that were left for the last command.
func timeoutError(seconds int64) error {
	return &remote.Error{Message: "The backup timeout of " + itoa(seconds) + " seconds has passed.", Code: backupstorage.TimeoutCode}
}

func compressorOf(ctx context.Context, d *live.Deps, server int64) (string, error) {
	var percentage sql.NullInt64
	err := d.DB.QueryRowContext(ctx, `SELECT backup_compression_cpu_percentage FROM server_settings WHERE server_id = $1`, server).Scan(&percentage)
	return backupstorage.Compressor(percentage.Int64), err
}

func seconds(n int64) time.Duration { return time.Duration(n) * time.Second }

// recoveredURL is the page of the resource, or of the instance when a parent of the resource is gone.
func recoveredURL(ctx context.Context, d *live.Deps, link string) (string, error) {
	if link != "" {
		return link, nil
	}
	base, err := baseURL(ctx, d)
	return cmp.Or(base, notices.AppURL()), err
}
