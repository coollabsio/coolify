package jobmessages

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func TestQueuedDeliveries(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	var seed [8]byte
	rand.Read(seed[:])
	schema := fmt.Sprintf("job_pilot_%x", seed)
	ctx := t.Context()
	queue, err := jobqueue.Open(ctx, dsn, schema, map[string]jobqueue.Handler{
		"SendWebhookJob":           SendWebhookJob,
		"SendMessageToDiscordJob":  SendMessageToDiscordJob,
		"SendVerificationEmailJob": SendVerificationEmailJob,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	if err = queue.Install(ctx, Install); err != nil {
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
	if _, err = db.Exec(ctx, `INSERT INTO jobmessages_channels(team_id,channel) VALUES (0,'Webhook'),(1,'Webhook')`); err != nil {
		t.Fatal(err)
	}

	add := func(replies string, tracked bool) int64 {
		t.Helper()
		var id int64
		err := db.QueryRow(ctx, `INSERT INTO jobmessages_requests(team_id,channel,message,responses,tracked)
VALUES(0,'Webhook','{"Endpoint":"https://example.com/hook","Payload":{"event":"test"}}',$1,$2) RETURNING id`, replies, tracked).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	enqueue := func(kind string, team, id int64, limit int) {
		t.Helper()
		payload := json.RawMessage(fmt.Sprintf(`{"team_id":%d,"request_id":%d}`, team, id))
		_, err := queue.Enqueue(ctx, jobqueue.Job{Kind: kind, Key: fmt.Sprintf("%d-%d", team, id), Payload: payload, AvailableAt: now, MaxAttempts: limit, BackoffSeconds: 10})
		if err != nil {
			t.Fatal(err)
		}
	}
	work := func(want string) {
		t.Helper()
		res, err := queue.Work(ctx, now)
		if err != nil || res.State != want {
			t.Fatalf("worker result %+v, %v", res, err)
		}
	}
	state := func(count int, enabled bool) {
		t.Helper()
		var ok bool
		err := db.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(CASE WHEN team_id=0 THEN failure_count=$1 AND enabled=$2 ELSE failure_count=0 AND enabled END)
FROM jobmessages_channels WHERE channel='Webhook'`, count, enabled).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("incorrect channel state, want %d enabled=%v", count, enabled)
		}
	}

	if _, err := db.Exec(ctx, `INSERT INTO jobmessages_users(id,email,expiry_minutes) VALUES (0,'owner@example.com',45)`); err != nil {
		t.Fatal(err)
	}
	for i, payload := range []string{
		`{"user_id":0,"instance_url":"https://other.invalid"}`,
		`{"user_id":1}`,
		`{"user_id":0}`,
	} {
		_, err := queue.Enqueue(ctx, jobqueue.Job{Kind: "SendVerificationEmailJob", Key: fmt.Sprintf("verify-%d", i), Payload: json.RawMessage(payload), AvailableAt: now, MaxAttempts: 1})
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			work("failed")
		} else {
			work("finished")
		}
	}
	var ok bool
	err = db.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(user_id=0 AND expires_at=$1 AND mail_view='emails.email-verification')
FROM jobmessages_verifications`, now.Add(45*time.Minute)).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("wrong verification recipient or expiry")
	}

	const failed = `[{"First":{"Status":410}}]`
	id := add(failed, true)
	enqueue("SendWebhookJob", 1, id, 1)
	work("failed")
	enqueue("SendMessageToDiscordJob", 0, id, 1)
	work("failed")
	state(0, true)
	enqueue("SendWebhookJob", 0, id, 5)
	work("finished")
	state(1, true)
	// Test notifications do not count toward disabling a channel.
	enqueue("SendWebhookJob", 0, add(failed, false), 5)
	work("finished")
	state(1, true)

	enqueue("SendWebhookJob", 0, add(`[{"First":{"Status":429}},{"First":{"Status":204}}]`, true), 5)
	work("retry")
	state(1, true)
	now = now.Add(9 * time.Second)
	work("idle")
	now = now.Add(time.Second)
	work("finished")
	state(0, true)

	for i := 0; i < 3; i++ {
		id = add(failed, true)
		enqueue("SendWebhookJob", 0, id, 5)
		work("finished")
	}
	state(0, false)
	var disabled int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM jobmessages_requests WHERE auto_disabled AND posts=1 AND outcome='configuration_failure'`).Scan(&disabled); err != nil || disabled != 1 {
		t.Fatal("missing or repeated channel disable transition")
	}
	// Another queue ID carrying the same reference must not recount it.
	_, err = queue.Enqueue(ctx, jobqueue.Job{Kind: "SendWebhookJob", Key: "repeat", Payload: json.RawMessage(fmt.Sprintf(`{"team_id":0,"request_id":%d}`, id)), AvailableAt: now})
	if err != nil {
		t.Fatal(err)
	}
	work("finished")
	state(0, false)
}
