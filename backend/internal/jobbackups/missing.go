// Package jobbackups checks synthetic backup schedules in the job pilot.
// The fixture supplies the resolved resource, server transfer state and
// enabled backup_failure channels. Nothing is sent outside PostgreSQL.
package jobbackups

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

func checkSchema(ctx context.Context, tx pgx.Tx) error {
	var allowed bool
	if err := tx.QueryRow(ctx, `
        SELECT current_database() = 'coolify_testing'
           AND current_schema() ~ '^job_pilot_[0-9a-f]{16}$'
           AND cardinality(current_schemas(false)) = 1`).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return errors.New("backup checks need an isolated job pilot schema")
	}
	return nil
}

// Install creates only fixture inputs and captured effects. In particular,
// this never claims PHP's notification_throttles rows.
func Install(ctx context.Context, tx pgx.Tx) error {
	if err := checkSchema(ctx, tx); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
        CREATE TABLE IF NOT EXISTS jobbackups_teams (
            team_id bigint PRIMARY KEY,
            backup_failure_channels text[] NOT NULL DEFAULT '{}'
        );
        CREATE TABLE IF NOT EXISTS jobbackups_schedules (
            kind text NOT NULL CHECK (kind IN ('database','volume')),
            id bigint NOT NULL, uuid text NOT NULL, team_id bigint NOT NULL,
            enabled boolean NOT NULL DEFAULT false,
            missing_backup_notification_days integer NOT NULL DEFAULT 0,
            created_at timestamptz, last_execution_at timestamptz,
            transferred boolean NOT NULL DEFAULT false,
            resource_name text, description text, storage_name text,
            directory boolean NOT NULL DEFAULT false, resource_url text,
            PRIMARY KEY (kind,id)
        );
        CREATE TABLE IF NOT EXISTS jobbackups_executions (
            kind text NOT NULL, backup_id bigint NOT NULL,
            id bigint NOT NULL, created_at timestamptz NOT NULL,
            PRIMARY KEY (kind,backup_id,id),
            FOREIGN KEY (kind,backup_id) REFERENCES jobbackups_schedules(kind,id)
        );
        CREATE TABLE IF NOT EXISTS jobbackups_claims (
            kind text NOT NULL, backup_id bigint NOT NULL,
            sent_at timestamptz NOT NULL, PRIMARY KEY (kind,backup_id)
        );
        CREATE TABLE IF NOT EXISTS jobbackups_notifications (
            kind text NOT NULL, backup_id bigint NOT NULL,
            team_id bigint NOT NULL, channels text[] NOT NULL,
            webhook jsonb NOT NULL, sent_at timestamptz NOT NULL
        )`)
	return err
}

func CheckMissingDatabaseBackups(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return check(ctx, tx, payload, "database")
}

func CheckMissingVolumeBackups(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return check(ctx, tx, payload, "volume")
}

type schedule struct {
	id, team            int64
	uuid, name, storage string
	url                 *string
	days                int
	created, executed   *time.Time
	channels            []string
}

// A database checkpoint survives deletion of execution logs. Older rows
// without a checkpoint use latest(created_at). Volumes use latestOfMany(id).
const schedules = `
 SELECT s.id,s.team_id,s.uuid,s.missing_backup_notification_days,
        s.created_at,
        COALESCE(CASE WHEN s.kind='database' THEN s.last_execution_at END,
            (SELECT e.created_at FROM jobbackups_executions e
             WHERE e.kind=s.kind AND e.backup_id=s.id
             ORDER BY CASE WHEN e.kind='database' THEN e.created_at END DESC, e.id DESC LIMIT 1)),
        CASE WHEN s.kind='database' THEN COALESCE(s.resource_name,s.description,s.uuid)
             ELSE COALESCE(s.resource_name,'Unknown resource') END,
        CASE WHEN s.directory THEN 'Directory ' ELSE 'Volume ' END || COALESCE(s.storage_name,'Unknown storage'),
        s.resource_url,t.backup_failure_channels
 FROM jobbackups_schedules s JOIN jobbackups_teams t ON t.team_id=s.team_id
 WHERE s.kind=$1 AND s.id>$2 AND s.enabled AND s.missing_backup_notification_days>0
   AND NOT s.transferred AND cardinality(t.backup_failure_channels)>0
 ORDER BY s.id LIMIT 100`

func check(ctx context.Context, tx pgx.Tx, payload json.RawMessage, kind string) error {
	var tick struct {
		Now time.Time `json:"now"`
	}
	if json.Unmarshal(payload, &tick) != nil || tick.Now.IsZero() {
		return errors.New("missing or invalid backup check time")
	}
	if err := checkSchema(ctx, tx); err != nil {
		return err
	}
	now := tick.Now.UTC().Truncate(time.Second)
	var last int64 = -1
	for {
		rows, err := tx.Query(ctx, schedules, kind, last)
		if err != nil {
			return err
		}
		batch, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (schedule, error) {
			var s schedule
			err := row.Scan(&s.id, &s.team, &s.uuid, &s.days, &s.created, &s.executed, &s.name, &s.storage, &s.url, &s.channels)
			return s, err
		})
		if err != nil {
			return err
		}
		for _, s := range batch {
			last = s.id
			active := s.executed
			if active == nil {
				active = s.created
			}
			if active == nil || active.After(now.AddDate(0, 0, -s.days)) {
				continue
			}

			// Claim and capture together. A failed insert leaves the incident
			// available to retry. New activity strictly after a claim rearms it.
			_, err := tx.Exec(ctx, `
                WITH claimed AS (
                    INSERT INTO jobbackups_claims (kind,backup_id,sent_at) VALUES ($1,$2,$3)
                    ON CONFLICT (kind,backup_id) DO UPDATE SET sent_at=EXCLUDED.sent_at
                    WHERE jobbackups_claims.sent_at < $4
                    RETURNING kind,backup_id,sent_at
                )
                INSERT INTO jobbackups_notifications (kind,backup_id,sent_at,team_id,channels,webhook)
                SELECT kind,backup_id,sent_at,$5,$6,$7 FROM claimed`,
				kind, s.id, now, active, s.team, s.channels, s.webhook(kind))
			if err != nil {
				return err
			}
		}
		if len(batch) < 100 {
			return nil
		}
	}
}

func (s schedule) webhook(kind string) map[string]any {
	var last *string
	if s.executed != nil {
		value := s.executed.UTC().Format(time.DateTime)
		last = &value
	}
	data := map[string]any{
		"success": false, "backup_uuid": s.uuid, "days": s.days, "last_execution_at": last,
	}
	if kind == "database" {
		data["event"] = "backup_missing"
		data["message"] = "Scheduled database backup missing"
		data["database_name"] = s.name
	} else {
		data["event"] = "volume_backup_missing"
		data["message"] = "Scheduled storage backup missing"
		data["resource_name"] = s.name
		data["storage"] = s.storage
		data["url"] = s.url
	}
	return data
}
