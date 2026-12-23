package jobcleanup

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestTransactionalCleanup(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Host != "127.0.0.1" || cfg.Database != "coolify_testing" || len(cfg.Fallbacks) != 0 {
		t.Fatal("unsafe cleanup test database")
	}
	ctx := t.Context()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, "SET LOCAL search_path TO public"); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(Install(ctx, tx), errFixture) {
		t.Fatal("public schema was accepted")
	}
	var id [8]byte
	rand.Read(id[:])
	schema := pgx.Identifier{fmt.Sprintf("job_pilot_%x", id)}.Sanitize()
	if _, err = tx.Exec(ctx, "CREATE SCHEMA "+schema+"; SET LOCAL search_path TO "+schema); err != nil {
		t.Fatal(err)
	}
	if err = Install(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "INSERT INTO jobcleanup_fixtures VALUES(1,$1),(2,$1)", snapshot(t)); err != nil {
		t.Fatal(err)
	}
	read := func(id int) State {
		t.Helper()
		var state State
		if err := tx.QueryRow(ctx, "SELECT state FROM jobcleanup_fixtures WHERE id=$1", id).Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	payload := json.RawMessage(`{"fixture":1,"now":"2026-02-04T12:00:00Z","server_id":0,"s3_storage_id":4,"key":"coolify-file-downloads/file"}`)
	attempt, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := CleanupInstanceStuffsJob(ctx, attempt, payload); err != nil {
		t.Fatal(err)
	}
	if err := attempt.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if len(read(1).Invitations) != 5 {
		t.Fatal("handler committed outside worker transaction")
	}
	for _, handler := range []func(context.Context, pgx.Tx, json.RawMessage) error{CleanupInstanceStuffsJob, CleanupLivewireTemporaryUploads, CleanupUnusedSshKeys, DeleteFileDownloadJob, CleanupHelperContainersJob, CleanupOrphanedPreviewContainersJob} {
		if !errors.Is(handler(ctx, tx, json.RawMessage(`{"fixture":1}`)), errFixture) {
			t.Fatal("missing timestamp accepted")
		}
		if err := handler(ctx, tx, payload); err != nil {
			t.Fatal(err)
		}
	}
	result := read(1)
	if len(result.Invitations) != 1 || len(result.Uploads) != 3 || len(result.KeyFiles) != 6 || len(result.Downloads) != 2 || len(result.Containers) != 7 {
		t.Fatal("worker did not persist cleanup")
	}
	if len(read(2).Invitations) != 5 {
		t.Fatal("other fixture changed")
	}
}
