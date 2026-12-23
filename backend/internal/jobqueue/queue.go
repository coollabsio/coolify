package jobqueue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	schemaName = regexp.MustCompile("^job_pilot_[a-f0-9]{16}$")
	errUnsafe  = errors.New("expected an isolated job fixture")
)

// Queue holds one worker connection. Concurrent workers each open their own.
type Queue struct {
	conn     *pgx.Conn
	schema   string
	handlers map[string]Handler
}

type Job struct {
	Kind           string          `json:"kind"`
	Key            string          `json:"key"`
	Payload        json.RawMessage `json:"payload"`
	AvailableAt    time.Time       `json:"available_at"`
	MaxAttempts    int             `json:"max_attempts,omitempty"`
	BackoffSeconds int             `json:"backoff_seconds,omitempty"`
}

type Result struct {
	ID       int64  `json:"id,omitempty"`
	State    string `json:"state"`
	Attempts int    `json:"attempts"`
}

func Open(ctx context.Context, dsn, schema string, handlers map[string]Handler) (*Queue, error) {
	if dsn == "" || !schemaName.MatchString(schema) {
		return nil, errUnsafe
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Host != "127.0.0.1" || cfg.Database != "coolify_testing" || len(cfg.Fallbacks) > 0 {
		return nil, errUnsafe
	}
	cfg.RuntimeParams["search_path"] = schema
	cfg.RuntimeParams["timezone"] = "UTC"
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Queue{conn: conn, schema: schema, handlers: handlers}, nil
}

func (q *Queue) Close() {
	q.conn.Close(context.Background())
}

// All SQL runs inside a private schema. Refuse missing schemas outside init.
func (q *Queue) transaction(ctx context.Context, install bool, fn func(pgx.Tx) error) error {
	tx, err := q.conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if install {
		if _, err := tx.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{q.schema}.Sanitize()); err != nil {
			return err
		}
	}
	var isolated bool
	if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing' AND current_schema()=$1`, q.schema).Scan(&isolated); err != nil || !isolated {
		return errUnsafe
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (q *Queue) Install(ctx context.Context, fixtures ...Installer) error {
	return q.transaction(ctx, true, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			CREATE TABLE IF NOT EXISTS pilot_jobs (
				id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
				kind text NOT NULL, dedup_key text NOT NULL, payload jsonb NOT NULL,
				state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','retry','finished','failed')),
				available_at timestamptz NOT NULL,
				max_attempts integer NOT NULL CHECK (max_attempts BETWEEN 1 AND 5),
				backoff_seconds integer NOT NULL CHECK (backoff_seconds BETWEEN 1 AND 86400),
				attempts integer NOT NULL DEFAULT 0,
				UNIQUE(kind,dedup_key)
			);
			CREATE INDEX IF NOT EXISTS pilot_jobs_due ON pilot_jobs(available_at,id) WHERE state IN ('queued','retry')`)
		if err != nil {
			return err
		}
		for _, fixture := range fixtures {
			if err := fixture(ctx, tx); err != nil {
				return err
			}
		}
		return nil
	})
}

// Enqueue is idempotent for a logical job even after it finishes. Retries
// and duplicate deliveries never change its original scheduling policy.
func (q *Queue) Enqueue(ctx context.Context, j Job) (Result, error) {
	if j.MaxAttempts == 0 {
		j.MaxAttempts = 1
	}
	if j.BackoffSeconds == 0 {
		j.BackoffSeconds = 60
	}
	raw := bytes.TrimSpace(j.Payload)
	if q.handlers[j.Kind] == nil || strings.TrimSpace(j.Key) == "" || len(j.Key) > 255 ||
		j.AvailableAt.IsZero() || j.MaxAttempts < 1 || j.MaxAttempts > 5 ||
		j.BackoffSeconds < 1 || j.BackoffSeconds > 86400 ||
		!json.Valid(raw) || raw[0] != '{' {
		return Result{}, errors.New("invalid job")
	}
	var result Result
	err := q.transaction(ctx, false, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO pilot_jobs(kind,dedup_key,payload,available_at,max_attempts,backoff_seconds)
			VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT(kind,dedup_key) DO NOTHING`,
			j.Kind, j.Key, raw, j.AvailableAt, j.MaxAttempts, j.BackoffSeconds)
		if err != nil {
			return err
		}
		// Read after the insert so concurrent producers see the committed job.
		err = tx.QueryRow(ctx, `
			SELECT id,state,attempts FROM pilot_jobs
			WHERE kind=$1 AND dedup_key=$2 AND payload=$3 AND max_attempts=$4 AND backoff_seconds=$5`,
			j.Kind, j.Key, raw, j.MaxAttempts, j.BackoffSeconds).Scan(&result.ID, &result.State, &result.Attempts)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("job key already used with different parameters")
		}
		return err
	})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

// Work handles at most one due job. The row stays locked through the
// acknowledgement. On disconnect PostgreSQL releases it and undoes the work.
func (q *Queue) Work(ctx context.Context, now time.Time) (Result, error) {
	var result Result
	err := q.transaction(ctx, false, func(tx pgx.Tx) error {
		var kind string
		var payload json.RawMessage
		var limit, backoff int
		err := tx.QueryRow(ctx, `
			SELECT id,kind,payload,attempts,max_attempts,backoff_seconds FROM pilot_jobs
			WHERE state IN ('queued','retry') AND available_at <= $1
			ORDER BY available_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`, now).
			Scan(&result.ID, &kind, &payload, &result.Attempts, &limit, &backoff)
		if errors.Is(err, pgx.ErrNoRows) {
			result.State = "idle"
			return nil
		}
		if err != nil {
			return err
		}
		handler := q.handlers[kind]
		if handler == nil {
			return errors.New("job is not registered")
		}
		// A savepoint lets us persist the failure even after a SQL error.
		result.Attempts++
		err = pgx.BeginFunc(ctx, tx, func(sub pgx.Tx) error {
			return handler(context.WithValue(ctx, jobKey{}, currentJob{result, now.UTC()}), sub, payload)
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		result.State = "finished"
		if err != nil {
			result.State = "failed"
			if result.Attempts < limit {
				result.State = "retry"
			}
		}
		_, err = tx.Exec(ctx, `
			UPDATE pilot_jobs SET state=$2, attempts=$3,
				available_at=CASE WHEN $2='retry' THEN $4 ELSE available_at END
			WHERE id=$1`, result.ID, result.State, result.Attempts, now.Add(time.Duration(backoff)*time.Second))
		return err
	})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}
