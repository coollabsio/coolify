// Package jobhealth replays server jobs against synthetic observations. Only
// the private job queue's PostgreSQL transaction may persist effects.
package jobhealth

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

var invalid = errors.New("invalid health fixture")

// Install stores resolved settings separately from recorded transport results.
// No server addresses, file paths or credentials are required.
func Install(ctx context.Context, tx pgx.Tx) error {
	var isolated bool
	if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing' AND
 current_schema() ~ '^job_pilot_[a-f0-9]{16}$' AND cardinality(current_schemas(false))=1`).Scan(&isolated); err != nil || !isolated {
		return invalid
	}
	_, err := tx.Exec(ctx, `
 CREATE TABLE IF NOT EXISTS jobhealth_teams (
   id bigint PRIMARY KEY CHECK(id>=0), server_limit int NOT NULL CHECK(server_limit>=0)
 );
 CREATE TABLE IF NOT EXISTS jobhealth_servers (
   id bigint PRIMARY KEY CHECK(id>=0), team_id bigint NOT NULL REFERENCES jobhealth_teams,
   created_at timestamptz NOT NULL, transferred boolean NOT NULL DEFAULT false,
   force_disabled boolean NOT NULL DEFAULT false,
   state jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(state)='object'),
   observation jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(observation)='object'),
   UNIQUE(team_id,id)
 );
 CREATE TABLE IF NOT EXISTS jobhealth_volumes (
   id bigint PRIMARY KEY CHECK(id>=0), team_id bigint NOT NULL REFERENCES jobhealth_teams,
   pending_initialization boolean NOT NULL DEFAULT true,
   host_file boolean NOT NULL DEFAULT false, detached boolean NOT NULL DEFAULT false,
   save_results boolean[] NOT NULL
 );
 CREATE TABLE IF NOT EXISTS jobhealth_effects (
   id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
   job_id bigint NOT NULL REFERENCES pilot_jobs, team_id bigint NOT NULL REFERENCES jobhealth_teams,
   target_id bigint NOT NULL, kind text NOT NULL
 )`)
	return err
}

// IDs are pointers because both the root team and localhost have ID zero.
type request struct {
	Team        *int64          `json:"team_id"`
	Server      *int64          `json:"server_id"`
	Volume      *int64          `json:"volume_id"`
	Percentage  json.RawMessage `json:"percentage"`
	ClaimedHash string          `json:"claimed_hash"`
}

func decode(ctx context.Context, raw json.RawMessage) (request, error) {
	var r request
	if jobqueue.JobID(ctx) == 0 || json.Unmarshal(raw, &r) != nil || r.Team == nil || *r.Team < 0 {
		return request{}, invalid
	}
	return r, nil
}

func capture(ctx context.Context, tx pgx.Tx, team, id int64, effects ...string) error {
	for _, kind := range effects {
		if _, err := tx.Exec(ctx, `INSERT INTO jobhealth_effects(job_id,team_id,target_id,kind) VALUES($1,$2,$3,$4)`, jobqueue.JobID(ctx), team, id, kind); err != nil {
			return err
		}
	}
	return nil
}

type server struct {
	id                    int64
	disabled, transferred bool
	state
	observed observation
	effects  []string
}

type transition func(*server, request, time.Time) error

func run(ctx context.Context, tx pgx.Tx, raw json.RawMessage, step transition) error {
	r, err := decode(ctx, raw)
	if err != nil || r.Server == nil {
		return invalid
	}
	s := server{id: *r.Server}
	err = tx.QueryRow(ctx, `SELECT force_disabled,transferred,'{"disk_threshold":80}'::jsonb || state,observation FROM jobhealth_servers
 WHERE team_id=$1 AND id=$2 FOR UPDATE`, *r.Team, s.id).Scan(&s.disabled, &s.transferred, &s.state, &s.observed)
	if err != nil {
		return err
	}
	if s.transferred {
		return nil
	}
	if err = step(&s, r, jobqueue.Now(ctx)); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE jobhealth_servers SET force_disabled=$3,transferred=$4,state=$5 WHERE team_id=$1 AND id=$2`, *r.Team, s.id, s.disabled, s.transferred, s.state)
	if err != nil {
		return err
	}
	return capture(ctx, tx, *r.Team, s.id, s.effects...)
}

func ServerConnectionCheckJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	return run(ctx, tx, raw, (*server).connection)
}
func ServerCloudProviderStatusCheckJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	return run(ctx, tx, raw, (*server).cloud)
}
func ServerCheckJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	return run(ctx, tx, raw, (*server).check)
}
func ServerStorageCheckJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	return run(ctx, tx, raw, (*server).storage)
}
func CheckAndStartSentinelJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	return run(ctx, tx, raw, (*server).sentinel)
}
func RefreshDefaultRedirectJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	return run(ctx, tx, raw, (*server).redirect)
}

// A volume remains pending if any destination failed. Host files and detached
// volumes are no-ops in LocalFileVolume::saveStorageOnServer.
func ServerStorageSaveJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	r, err := decode(ctx, raw)
	if err != nil || r.Volume == nil {
		return invalid
	}
	var skip bool
	var results []bool
	err = tx.QueryRow(ctx, `SELECT host_file OR detached,save_results FROM jobhealth_volumes
 WHERE team_id=$1 AND id=$2 FOR UPDATE`, *r.Team, *r.Volume).Scan(&skip, &results)
	if err != nil {
		return err
	}
	if !skip {
		if len(results) == 0 {
			return invalid
		}
		for _, ok := range results {
			if !ok {
				return errors.New("recorded save failed")
			}
			if err = capture(ctx, tx, *r.Team, *r.Volume, "SaveStorageOnServer"); err != nil {
				return err
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE jobhealth_volumes SET pending_initialization=false WHERE team_id=$1 AND id=$2 AND pending_initialization`, *r.Team, *r.Volume)
	return err
}

func ServerLimitCheckJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	r, err := decode(ctx, raw)
	if err != nil {
		return err
	}
	var limit int
	if err = tx.QueryRow(ctx, `SELECT server_limit FROM jobhealth_teams WHERE id=$1 FOR UPDATE`, *r.Team).Scan(&limit); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id,force_disabled FROM jobhealth_servers WHERE team_id=$1 AND NOT transferred
 ORDER BY created_at DESC,id DESC FOR UPDATE`, *r.Team)
	if err != nil {
		return err
	}
	type item struct {
		ID       int64
		Disabled bool
	}
	servers, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
	if err != nil {
		return err
	}
	excess := len(servers) - limit
	for i, s := range servers {
		if excess > 0 && i >= excess {
			break
		}
		if excess <= 0 && !s.Disabled {
			continue
		}
		_, err = tx.Exec(ctx, `UPDATE jobhealth_servers SET force_disabled=$3 WHERE team_id=$1 AND id=$2 AND NOT transferred`, *r.Team, s.ID, excess > 0)
		if err != nil {
			return err
		}
		if excess > 0 {
			err = capture(ctx, tx, *r.Team, s.ID, "RemoveCachedSshKey", "ForceDisabled")
		} else {
			err = capture(ctx, tx, *r.Team, s.ID, "ForceEnabled")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// PHP accepts a number or a numeric string. A missing value selects the
// recorded storage probe. Zero is treated as an unavailable measurement.
func usage(raw json.RawMessage, probe int) (int, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return probe, nil
	}
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return 0, invalid
	}
	return strconv.Atoi(n.String())
}
