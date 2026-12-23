// Package jobcleanup applies Coolify cleanup jobs to synthetic snapshots.
// The queue transaction owns each snapshot. There is no filesystem, SSH,
// process, S3 or production database adapter in this package.
package jobcleanup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

type State struct {
	Cloud           bool            `json:"cloud"`
	PreviewServers  []PreviewServer `json:"preview_servers"`
	Invitations     []Invitation    `json:"invitations"`
	Users           []User          `json:"users"`
	Throttles       []Throttle      `json:"throttles"`
	Deployments     []Deployment    `json:"deployments"`
	Backups         []Schedule      `json:"backups"`
	NextRetention   time.Time       `json:"next_retention"`
	NextOrphanSweep time.Time       `json:"next_orphan_sweep"`
	Uploads         []File          `json:"uploads"`
	KeyFiles        []File          `json:"key_files"`
	Keys            []Key           `json:"keys"`
	Downloads       []Download      `json:"downloads"`
	Containers      []Container     `json:"containers"`
	Transfers       []Transfer      `json:"transfers"`
}

type request struct {
	Fixture   int64     `json:"fixture"`
	Now       time.Time `json:"now"`
	ServerID  *int64    `json:"server_id"`
	StorageID *int64    `json:"s3_storage_id"`
	Key       string    `json:"key"`
}

var validSchema = regexp.MustCompile("^job_pilot_[0-9a-f]{16}$")
var errFixture = errors.New("expected an isolated cleanup fixture")

// Qualify the table explicitly. A missing table must never fall back to public.
func table(ctx context.Context, tx pgx.Tx) (string, error) {
	cfg := tx.Conn().Config()
	if cfg.Host != "127.0.0.1" || cfg.Database != "coolify_testing" {
		return "", errFixture
	}
	var db, schema string
	if err := tx.QueryRow(ctx, "SELECT current_database(), current_schema()").Scan(&db, &schema); err != nil {
		return "", err
	}
	if db != "coolify_testing" || !validSchema.MatchString(schema) {
		return "", errFixture
	}
	return pgx.Identifier{schema, "jobcleanup_fixtures"}.Sanitize(), nil
}

func Install(ctx context.Context, tx pgx.Tx) error {
	target, err := table(ctx, tx)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS "+target+" (id bigint PRIMARY KEY, state jsonb NOT NULL CHECK (jsonb_typeof(state)='object'))")
	return err
}

func apply(ctx context.Context, tx pgx.Tx, payload json.RawMessage, run func(*State, request) error) error {
	var r request
	if json.Unmarshal(payload, &r) != nil || r.Fixture <= 0 || r.Now.IsZero() {
		return errFixture
	}
	r.Now = r.Now.UTC()
	target, err := table(ctx, tx)
	if err != nil {
		return err
	}
	var raw []byte
	if err := tx.QueryRow(ctx, "SELECT state FROM "+target+" WHERE id=$1 FOR UPDATE", r.Fixture).Scan(&raw); err != nil {
		return err
	}
	var state State
	// Refuse to overwrite snapshots containing data this worker cannot preserve.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&state) != nil {
		return errFixture
	}
	if err := run(&state, r); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE "+target+" SET state=$2 WHERE id=$1", r.Fixture, state)
	return err
}

func CleanupInstanceStuffsJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return apply(ctx, tx, payload, cleanupInstance)
}

func CleanupLivewireTemporaryUploads(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return apply(ctx, tx, payload, cleanupUploads)
}

func CleanupUnusedSshKeys(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return apply(ctx, tx, payload, cleanupKeys)
}

func DeleteFileDownloadJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return apply(ctx, tx, payload, deleteDownload)
}

func CleanupHelperContainersJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return apply(ctx, tx, payload, cleanupContainers)
}

func CleanupOrphanedPreviewContainersJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return apply(ctx, tx, payload, cleanupPreviews)
}
