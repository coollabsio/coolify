package jobbilling

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func TestBillingWorker(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	var nonce [8]byte
	rand.Read(nonce[:])
	schema := fmt.Sprintf("job_pilot_%x", nonce)
	ctx := t.Context()
	handlers := map[string]jobqueue.Handler{
		"VerifyStripeSubscriptionStatusJob": VerifyStripeSubscriptionStatusJob,
		"SubscriptionInvoiceFailedJob":      SubscriptionInvoiceFailedJob,
		"UpdateStripeCustomerEmailJob":      UpdateStripeCustomerEmailJob,
		"StripeProcessJob":                  StripeProcessJob,
	}
	q, err := jobqueue.Open(ctx, dsn, schema, handlers)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if err = q.Install(ctx, Install); err != nil {
		t.Fatal(err)
	}
	quoted := pgx.Identifier{schema}.Sanitize()
	defer func() {
		if _, err := conn.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	if _, err := conn.Exec(ctx, "SET search_path TO "+quoted); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "INSERT INTO jobbilling_teams(id,snapshot) VALUES (1,$1),(2,$1)", fixture(t)); err != nil {
		t.Fatal(err)
	}

	run := func(kind, key, payload, want string) {
		t.Helper()
		job := jobqueue.Job{Kind: kind, Key: key, AvailableAt: now, Payload: json.RawMessage(payload)}
		if _, err := q.Enqueue(ctx, job); err != nil {
			t.Fatal(err)
		}
		result, err := q.Work(ctx, now)
		if err != nil || result.State != want {
			t.Fatalf("%s returned %s, expected %s: %v", kind, result.State, want, err)
		}
	}
	check := func(sql string) {
		t.Helper()
		var ok bool
		if err := conn.QueryRow(ctx, sql).Scan(&ok); err != nil || !ok {
			t.Fatalf("unexpected billing result on %s: %v", sql, err)
		}
	}

	run("SubscriptionInvoiceFailedJob", "invoice", `{"team_id":1}`, "finished")
	check(`SELECT array_agg(user_id ORDER BY user_id)=ARRAY[41,42]::bigint[] FROM jobbilling_captures WHERE kind='subscription-invoice-failed'`)
	run("StripeProcessJob", "foreign", `{"team_id":1,"event":{"type":"customer.subscription.updated","data":{"object":{"customer":"customer","id":"current","status":"active","metadata":{"team_id":"2"}}}}}`, "failed")
	check(`SELECT bool_and(snapshot#>>'{subscriptions,0,stripe_invoice_paid}'='false') FROM jobbilling_teams`)
	run("StripeProcessJob", "intent", `{"team_id":1,"event":{"type":"invoice.payment_failed","data":{"object":{"customer":"customer","payment_intent":"declined"}}}}`, "finished")
	check(`SELECT available_at='2026-01-01 12:01:00Z' FROM jobbilling_captures WHERE kind='SubscriptionInvoiceFailedJob'`)
	run("VerifyStripeSubscriptionStatusJob", "verify", `{"team_id":1,"subscription_id":3}`, "finished")
	check(`SELECT snapshot#>>'{subscriptions,0,stripe_invoice_paid}'='true' AND snapshot#>>'{subscriptions,0,stripe_past_due}'='true' FROM jobbilling_teams WHERE id=1`)
	run("UpdateStripeCustomerEmailJob", "email", `{"team_id":1,"user_id":41,"old_email":"OWNER@example.test","new_email":"new@example.test"}`, "finished")
	check(`SELECT snapshot#>>'{customers,customer,email}'='new@example.test' FROM jobbilling_teams WHERE id=1`)
	check(`SELECT snapshot#>>'{customers,customer,email}'='owner@example.test' AND snapshot#>>'{subscriptions,0,stripe_invoice_paid}'='false' FROM jobbilling_teams WHERE id=2`)
	check(`SELECT count(*)=4 AND bool_and(team_id=1 AND job_id>0) FROM jobbilling_captures`)

	// Two distinct sessions can expire together. Only one reminder may be claimed.
	second, err := jobqueue.Open(ctx, dsn, schema, handlers)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	for _, key := range []string{"expired-a", "expired-b"} {
		_, err := q.Enqueue(ctx, jobqueue.Job{Kind: "StripeProcessJob", Key: key, AvailableAt: now, Payload: json.RawMessage(`{"team_id":2,"event":{"type":"checkout.session.expired","data":{"object":{"mode":"subscription","client_reference_id":"41:2"}}}}`)})
		if err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan bool, 2)
	for _, worker := range []*jobqueue.Queue{q, second} {
		go func() {
			result, err := worker.Work(ctx, now)
			done <- err == nil && result.State == "finished"
		}()
	}
	a, b := <-done, <-done
	if !a || !b {
		t.Fatal("failed to process expired checkouts")
	}
	check(`SELECT count(*)=1 FROM jobbilling_captures WHERE kind='SubscriptionCheckoutReminderJob' AND team_id=2 AND user_id=41`)

	// A rejected outbox insert cannot leave a partial update behind.
	if _, err := conn.Exec(ctx, `ALTER TABLE jobbilling_captures ADD CONSTRAINT fixture_limit CHECK (team_id<>2 OR kind<>'UpdateCustomerEmail')`); err != nil {
		t.Fatal(err)
	}
	run("UpdateStripeCustomerEmailJob", "rollback", `{"team_id":2,"user_id":41,"old_email":"OWNER@example.test","new_email":"new@example.test"}`, "failed")
	check(`SELECT snapshot#>>'{customers,customer,email}'='owner@example.test' FROM jobbilling_teams WHERE id=2`)
}
