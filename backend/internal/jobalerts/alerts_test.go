package jobalerts

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"testing"
	"time"

	"app/internal/jobqueue"

	"github.com/jackc/pgx/v5"
)

func fixture(t *testing.T) pgx.Tx {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	c, err := pgx.ParseConfig(dsn)
	if err != nil || c.Host != "127.0.0.1" || c.Database != "coolify_testing" || len(c.Fallbacks) != 0 {
		t.Fatal("expected isolated fixture database")
	}
	conn, err := pgx.ConnectConfig(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback(context.Background()) })
	var id [8]byte
	rand.Read(id[:])
	schema := pgx.Identifier{fmt.Sprintf("job_pilot_%x", id)}.Sanitize()
	exec(t, tx, "CREATE SCHEMA "+schema+"; SET LOCAL search_path TO "+schema)
	if err := Install(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	exec(t, tx, `INSERT INTO jobalerts_teams VALUES
		(0,'https://root.test',true,true),
		(1,'https://coolify.test',true,true),
		(2,'https://quiet.test',false,false)`)
	return tx
}

func exec(t *testing.T, tx pgx.Tx, sql string) {
	t.Helper()
	if _, err := tx.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

func check(t *testing.T, tx pgx.Tx, query string) {
	t.Helper()
	var ok bool
	if err := tx.QueryRow(t.Context(), query).Scan(&ok); err != nil || !ok {
		t.Fatalf("unexpected result for %s: %v", query, err)
	}
}

func TestExpirationWindowsAndMembership(t *testing.T) {
	tx := fixture(t)
	exec(t, tx, `
		INSERT INTO jobalerts_members VALUES(0,7),(1,7),(2,8);
		INSERT INTO jobalerts_tokens
		SELECT id,team,owner,'App\Models\User',name, '2026-03-01 12:00Z'::timestamptz-lifetime,
			'2026-03-01 12:00Z'::timestamptz+remaining,NULL
		FROM (VALUES
			(1,1,7,'long',interval '1 second',interval '7 days'),
			(2,1,7,'exactly seven days',interval '5 days',interval '2 days'),
			(3,1,7,'short',interval '6 days',interval '1 day'),
			(4,1,7,'not yet',interval '1 day',interval '1 day 1 second'),
			(5,1,7,'expired',interval '1 day',interval '0 seconds'),
			(6,1,7,'never',interval '1 day',NULL),
			(7,1,7,'too early',interval '1 day',interval '7 days 1 second'),
			(8,1,8,'other team member',interval '1 day',interval '1 day'),
			(9,0,7,'root team',interval '1 day',interval '1 day'),
			(10,2,8,'no channels',interval '1 day',interval '1 day'),
			(11,1,7,'not user',interval '1 day',interval '1 day'),
			(12,1,7,'already sent',interval '1 day',interval '1 day')
		) t(id,team,owner,name,lifetime,remaining);
		UPDATE jobalerts_tokens SET tokenable_type='App\Models\Team' WHERE id=11;
		UPDATE jobalerts_tokens SET warned_at='2026-02-28 12:00Z' WHERE id=12;`)
	now := []byte(`{"now":"2026-03-01T12:00:00Z"}`)
	// A failed capture and its marker must be rolled back together.
	exec(t, tx, `ALTER TABLE jobalerts_captures ADD CONSTRAINT unavailable CHECK (false)`)
	err := pgx.BeginFunc(t.Context(), tx, func(attempt pgx.Tx) error {
		return ApiTokenExpirationWarning(t.Context(), attempt, now)
	})
	if err == nil {
		t.Fatal("expected failed capture")
	}
	check(t, tx, `SELECT count(*)=1 FROM jobalerts_tokens WHERE warned_at IS NOT NULL`)
	exec(t, tx, `ALTER TABLE jobalerts_captures DROP CONSTRAINT unavailable`)
	for range 2 {
		if err := ApiTokenExpirationWarning(t.Context(), tx, now); err != nil {
			t.Fatal(err)
		}
	}
	check(t, tx, `SELECT array_agg(id ORDER BY id)=ARRAY[1,3,10]::bigint[] FROM jobalerts_tokens WHERE warned_at='2026-03-01 12:00Z'`)
	check(t, tx, `SELECT count(*)=2 AND bool_and(team_id=1 AND channel='webhook')
		AND array_agg(body->>'token_name' ORDER BY body->>'token_name')=ARRAY['long','short'] FROM jobalerts_captures`)
	check(t, tx, `SELECT body='{"event":"api_token_expiring","success":false,"token_name":"long","expires_at":"2026-03-08 12:00:00",
		"url":"https://coolify.test/security/api-tokens",
		"message":"API token ''long'' expires on 2026-03-08 12:00:00. Rotate this token before it expires to avoid API outages."}'::jsonb
		FROM jobalerts_captures WHERE body->>'token_name'='long'`)
}

func TestStoppedResourceConfirmation(t *testing.T) {
	tx := fixture(t)
	exec(t, tx, `
		INSERT INTO jobalerts_resources(kind,id,team_id,name,uuid,fqdn,project,project_uuid,environment,environment_uuid,parent_id,
			pull_request_id,status,stopped_at) VALUES
		('application',1,1,'Api','app',NULL,'Shop','p','prod','e',NULL,0,'exited','2026-01-01 00:00Z'),
		('preview',1,1,'Old name','preview','one.test,two.test','Shop','p','prod','e',1,4,'exited:unhealthy','2026-01-01 00:00Z'),
		('service',1,1,'Shop stack','service',NULL,'Shop','p','prod','e',NULL,0,'running',NULL),
		('service_database',1,1,'Redis','redis',NULL,'Shop','p','prod','e',1,0,'exited','2026-01-01 00:00Z'),
		('database',1,0,'Postgres','db',NULL,'Admin','a','dev','d',NULL,0,'exited','2026-01-01 00:00Z');
		INSERT INTO jobalerts_deployments VALUES(1,0,'queued'),(1,2,'in_progress');`)
	run := func(kind, clock string) {
		t.Helper()
		payload := fmt.Sprintf(`{"type":%q,"id":1,"now":"2026-01-01T00:%sZ"}`, kind, clock)
		if err := NotifyResourceStopped(t.Context(), tx, []byte(payload)); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, tx, "UPDATE jobalerts_resources SET team_id=0 WHERE kind='preview'")
	run("preview", "02:00") // parent belongs to a different team
	exec(t, tx, "UPDATE jobalerts_resources SET team_id=1 WHERE kind='preview'")
	run("preview", "01:59")
	run("application", "02:00")
	run("service_application", "02:00") // deleted
	check(t, tx, `SELECT count(*)=0 FROM jobalerts_captures`)
	run("preview", "02:00")
	run("preview", "17:00") // PHP renews only after the interval.
	check(t, tx, `SELECT count(*)=1 FROM jobalerts_captures`)
	check(t, tx, `SELECT team_id=1 AND channel='webhook' AND body='{"event":"status_changed","status":"exited","success":false,
		"message":"Resource stopped","application_name":"Api PR #4","application_uuid":"preview","resource_name":"Api PR #4",
		"resource_uuid":"preview","url":"https://coolify.test/project/p/environment/e/application/app","project":"Shop","environment":"prod",
		"fqdn":"one.test"}'::jsonb FROM jobalerts_captures`)
	exec(t, tx, `INSERT INTO jobalerts_deployments VALUES(1,4,'in_progress')`)
	run("preview", "17:01")
	check(t, tx, `SELECT count(*)=1 FROM jobalerts_captures`)
	exec(t, tx, `UPDATE jobalerts_deployments SET status='failed'`)
	run("preview", "17:02")
	run("application", "17:02")
	run("service_database", "17:02")
	run("database", "17:02")
	check(t, tx, `SELECT count(*)=5 FROM jobalerts_captures`)
	check(t, tx, `SELECT team_id=0 AND body->>'url'='https://root.test/project/a/environment/d/database/db'
		AND body->'fqdn'='null'::jsonb FROM jobalerts_captures WHERE body->>'resource_uuid'='db'`)
	check(t, tx, `SELECT body->>'url'='https://coolify.test/project/p/environment/e/service/service'
		FROM jobalerts_captures WHERE body->>'resource_uuid'='redis'`)
}

func TestStoppedRecoversOrIsSuppressed(t *testing.T) {
	tx := fixture(t)
	exec(t, tx, `INSERT INTO jobalerts_resources(kind,id,team_id,name,uuid,project,project_uuid,environment,environment_uuid,status,stopped_at)
		VALUES ('application',1,1,'Api','app','Shop','p','prod','e','exited','2026-01-01 00:00Z')`)
	for _, change := range []string{
		"status='running:healthy'",
		"status='exited', restart_limit_reached=true",
		"restart_limit_reached=false, expected_until='2026-01-01 00:05:30Z'",
		"expected_until=NULL, team_id=2",
		"team_id=1, stopped_at=NULL",
	} {
		exec(t, tx, "UPDATE jobalerts_resources SET "+change)
		if err := NotifyResourceStopped(t.Context(), tx, []byte(`{"type":"application","id":1,"now":"2026-01-01T00:02:00Z"}`)); err != nil {
			t.Fatal(err)
		}
	}
	check(t, tx, `SELECT count(*)=0 FROM jobalerts_captures`)
	check(t, tx, `SELECT notified_at IS NULL FROM jobalerts_resources`)
}

func TestCheckoutCapture(t *testing.T) {
	tx := fixture(t)
	exec(t, tx, `INSERT INTO jobalerts_checkouts VALUES(1,'owner@example.test','https://checkout.test/one'),(2,'other@example.test','https://checkout.test/two')`)
	if err := SubscriptionCheckoutReminder(t.Context(), tx, []byte(`{"id":1,"now":"2026-01-01T00:00:00Z"}`)); err != nil {
		t.Fatal(err)
	}
	check(t, tx, `SELECT count(*)=1 AND bool_and(team_id IS NULL AND channel='mail' AND
		body='{"to":"owner@example.test","subject":"Coolify: Finish subscribing to Coolify Cloud",
		"view":"emails.subscription-checkout-reminder","data":{"checkoutUrl":"https://checkout.test/one"}}'::jsonb)
		FROM jobalerts_captures`)
}

func TestPHPAlertJobs(t *testing.T) {
	expected := os.Getenv("LARAVEL_GO_JOB_WEBHOOKS")
	if expected == "" {
		t.Skip("requires LaravelGoAlertJobsTest")
	}
	tx := fixture(t)
	exec(t, tx, `INSERT INTO jobalerts_members VALUES(1,7);
		INSERT INTO jobalerts_tokens VALUES(1,1,7,'App\Models\User','Deploy ''A''','2026-03-01 12:00Z','2026-03-02 12:00Z',NULL);
		INSERT INTO jobalerts_resources(kind,id,team_id,name,uuid,fqdn,project,project_uuid,environment,environment_uuid,status,stopped_at)
		VALUES('application',1,1,'Api','app','https://one.test,https://two.test','Shop','p','prod','e','exited','2026-03-01 11:58Z')`)
	for range 2 {
		if err := ApiTokenExpirationWarning(t.Context(), tx, []byte(`{"now":"2026-03-01T12:00:00Z"}`)); err != nil {
			t.Fatal(err)
		}
		if err := NotifyResourceStopped(t.Context(), tx, []byte(`{"type":"application","id":1,"now":"2026-03-01T12:00:00Z"}`)); err != nil {
			t.Fatal(err)
		}
	}
	var same bool
	err := tx.QueryRow(t.Context(), `SELECT bool_and(team_id=1 AND channel='webhook') AND jsonb_agg(body ORDER BY id)=$1::jsonb FROM jobalerts_captures`, expected).Scan(&same)
	if err != nil || !same {
		t.Fatalf("captured webhook payloads differ from PHP: %v", err)
	}
}

func TestQueueConfirmsOnlyNewUnexpectedStops(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, prior := range []string{"", " ", "exited:unhealthy"} {
		if _, ok := StopConfirmation("database", 1, prior, "exited", now, time.Time{}); ok {
			t.Fatal("scheduled a stop without an up to exited transition")
		}
	}
	if _, ok := StopConfirmation("database", 1, "running", "exited", now, now.Add(330*time.Second)); ok {
		t.Fatal("scheduled an intentional stop")
	}

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	var id [8]byte
	rand.Read(id[:])
	schema := fmt.Sprintf("job_pilot_%x", id)
	q, err := jobqueue.Open(t.Context(), dsn, schema, map[string]jobqueue.Handler{"NotifyResourceStoppedJob": NotifyResourceStopped})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	err = q.Install(t.Context(), Install, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO jobalerts_teams(id,base_url) VALUES(1,'https://coolify.test');
			INSERT INTO jobalerts_resources(kind,id,team_id,name,uuid,project,project_uuid,environment,environment_uuid,status,stopped_at)
			VALUES('database',1,1,'db','db-one','Shop','p','prod','e','exited','2026-01-01 00:00Z')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	defer func() {
		if _, err := conn.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	for range 2 {
		job, ok := StopConfirmation("database", 1, "running:healthy", "exited", now, time.Time{})
		if !ok {
			t.Fatal("did not schedule a stopped resource")
		}
		if _, err := q.Enqueue(t.Context(), job); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []string{"idle", "finished", "idle"} {
		got, err := q.Work(t.Context(), now.Add(time.Duration(119+i)*time.Second))
		if err != nil || got.State != want {
			t.Fatalf("check at +%ds: %v, %v", 119+i, got, err)
		}
	}
	var ok bool
	err = conn.QueryRow(t.Context(), "SELECT count(*)=1 AND bool_and(team_id=1 AND body->>'resource_uuid'='db-one') FROM "+pgx.Identifier{schema, "jobalerts_captures"}.Sanitize()).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("worker did not capture a single alert: %v", err)
	}
}
