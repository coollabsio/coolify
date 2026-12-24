// Package jobdispatch runs the manager of scheduled jobs against synthetic snapshots.
// The transaction captures decisions in PostgreSQL. There is no live publisher.
package jobdispatch

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func isolated(ctx context.Context, tx pgx.Tx) error {
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing'
        AND current_schema() ~ '^job_pilot_[0-9a-f]{16}$'
        AND cardinality(current_schemas(false)) = 1`).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errors.New("dispatch requires an isolated job fixture")
	}
	return nil
}

// Install accepts resolved PHP server flags and the resource's status, never
// a remote address, command, credential or production model.
func Install(ctx context.Context, tx pgx.Tx) error {
	if err := isolated(ctx, tx); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
    CREATE TABLE IF NOT EXISTS jobdispatch_servers (
        id bigint PRIMARY KEY CHECK(id>=0), team_id bigint NOT NULL CHECK(team_id>=0),
        settings jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(settings)='object'),
        UNIQUE(team_id,id)
    );
    CREATE TABLE IF NOT EXISTS jobdispatch_schedules (
        kind text NOT NULL CHECK(kind IN ('backups','tasks','volume-backups')),
        id bigint NOT NULL CHECK(id>=0), team_id bigint NOT NULL, server_id bigint NOT NULL,
        frequency text NOT NULL, enabled boolean NOT NULL DEFAULT true,
        resource_status text NOT NULL DEFAULT '',
        resource_type text NOT NULL DEFAULT 'application' CHECK(resource_type IN ('application','service')),
        PRIMARY KEY(kind,id), FOREIGN KEY(team_id,server_id) REFERENCES jobdispatch_servers(team_id,id)
    );
    CREATE TABLE IF NOT EXISTS jobdispatch_volume_executions (
        id bigint PRIMARY KEY CHECK(id>=0), backup_id bigint NOT NULL,
        kind text NOT NULL DEFAULT 'volume-backups' CHECK(kind='volume-backups'),
        stop_pending boolean NOT NULL DEFAULT false, s3_pending boolean NOT NULL DEFAULT false,
        needs_attention boolean NOT NULL DEFAULT false,
        FOREIGN KEY(kind,backup_id) REFERENCES jobdispatch_schedules(kind,id)
    );
    CREATE TABLE IF NOT EXISTS jobdispatch_clock (
        kind text NOT NULL, team_id bigint NOT NULL, target_id bigint NOT NULL,
        last_tick timestamptz NOT NULL,
        PRIMARY KEY(kind,team_id,target_id)
    );
    CREATE TABLE IF NOT EXISTS jobdispatch_decisions (
        id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
        kind text NOT NULL, team_id bigint NOT NULL, target_id bigint NOT NULL,
        scheduled_for timestamptz NOT NULL, skipped text NOT NULL, payload jsonb NOT NULL,
        UNIQUE(kind,team_id,target_id,scheduled_for)
    )`)
	return err
}

type options struct {
	Cloud    bool
	Timezone string
	Type     string
}

type run struct {
	options
	now     time.Time
	servers []server
}

func begin(ctx context.Context, tx pgx.Tx, payload json.RawMessage) (run, error) {
	r := run{now: jobqueue.Now(ctx)}
	if err := isolated(ctx, tx); err != nil {
		return r, err
	}
	if r.now.IsZero() || json.Unmarshal(payload, &r.options) != nil {
		return r, errors.New("invalid dispatch tick")
	}
	// Managers take locks in ID order. Keep the fixture snapshot stable until
	// all claims and delivery decisions commit together with the queue ack.
	rows, err := tx.Query(ctx, `SELECT id,team_id,settings FROM jobdispatch_servers ORDER BY id FOR UPDATE`)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var s server
		if err := rows.Scan(&s.id, &s.team, &s.flags); err != nil {
			return r, err
		}
		r.servers = append(r.servers, s)
	}
	return r, rows.Err()
}

type target struct {
	kind     string
	team, id int64
}

func (t target) last(ctx context.Context, tx pgx.Tx) (time.Time, error) {
	var at time.Time
	err := tx.QueryRow(ctx, `SELECT last_tick FROM jobdispatch_clock WHERE kind=$1 AND team_id=$2 AND target_id=$3`, t.kind, t.team, t.id).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	return at, err
}

func (t target) claim(ctx context.Context, tx pgx.Tx, at time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO jobdispatch_clock(kind,team_id,target_id,last_tick)
    VALUES($1,$2,$3,$4) ON CONFLICT(kind,team_id,target_id) DO UPDATE SET last_tick=EXCLUDED.last_tick
    WHERE jobdispatch_clock.last_tick<EXCLUDED.last_tick`, t.kind, t.team, t.id, at)
	return tag.RowsAffected() == 1, err
}

func (t target) record(ctx context.Context, tx pgx.Tx, at time.Time, reason string, payload map[string]bool) error {
	if payload == nil {
		payload = map[string]bool{}
	}
	_, err := tx.Exec(ctx, `INSERT INTO jobdispatch_decisions(kind,team_id,target_id,scheduled_for,skipped,payload)
        VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(kind,team_id,target_id,scheduled_for) DO NOTHING`,
		t.kind, t.team, t.id, at, reason, payload)
	return err
}
