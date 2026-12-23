package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"strings"
	"testing"

	"app/internal/jobplans"
	"github.com/jackc/pgx/v5"
)

func TestJobCommandReplaysOfflinePlans(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx := t.Context()
	t.Setenv("COOLIFY_ROOT", "../../..")
	var suffix [8]byte
	rand.Read(suffix[:])
	schema := fmt.Sprintf("job_pilot_%x", suffix)
	t.Setenv("LARAVEL_GO_TEST_SCHEMA", schema)
	if _, err := run(ctx, []string{"init"}, nil); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RuntimeParams["search_path"] = schema
	db, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	defer db.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")

	for _, tc := range []struct{ kind, operation, fixture string }{
		{"DatabaseStartJob", "database.start", "postgresql"},
		{"ApplicationDeploymentJob", "application.deploy", "dockerimage"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			var request int64
			err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
				var err error
				request, err = jobplans.CreateRequest(ctx, tx, 0, tc.operation, tc.fixture)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			input := fmt.Sprintf(`{"kind":%q,"key":"sample","payload":{"request_id":%d,"team_id":0},"available_at":"2026-01-01T00:00:00Z"}`, tc.kind, request)
			queued, err := run(ctx, []string{"enqueue"}, strings.NewReader(input))
			if err != nil || queued.State != "queued" {
				t.Fatalf("enqueue: %+v, %v", queued, err)
			}
			result, err := run(ctx, []string{"work", "2026-01-01T00:00:00Z"}, nil)
			if err != nil || result.State != "finished" || result.ID != queued.ID {
				t.Fatalf("work: %+v, %v", result, err)
			}
			var status string
			var calls, files int
			err = db.QueryRow(ctx, `SELECT status,call_count,file_count FROM jobplans_requests WHERE id=$1 AND job_id=$2 AND team_id=0`, request, queued.ID).Scan(&status, &calls, &files)
			if err != nil || status != "finished" || calls == 0 || files == 0 {
				t.Fatalf("plan: %q, %d calls, %d files, %v", status, calls, files, err)
			}
		})
	}
}
