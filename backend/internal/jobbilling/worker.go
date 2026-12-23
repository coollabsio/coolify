// Package jobbilling runs subscription decisions on synthetic, team-scoped
// snapshots. Provider replies come from fixtures. No transport is installed.
package jobbilling

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func Install(ctx context.Context, tx pgx.Tx) error {
	var isolated bool
	if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing' AND current_schema() ~ '^job_pilot_[a-f0-9]{16}$'`).Scan(&isolated); err != nil || !isolated {
		return errors.New("expected isolated billing fixture")
	}
	_, err := tx.Exec(ctx, `
	CREATE TABLE IF NOT EXISTS jobbilling_teams (
		id bigint PRIMARY KEY, snapshot jsonb NOT NULL
	);
	CREATE TABLE IF NOT EXISTS jobbilling_captures (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		team_id bigint NOT NULL REFERENCES jobbilling_teams,
		job_id bigint NOT NULL, kind text NOT NULL, available_at timestamptz NOT NULL,
		user_id bigint, subscription_id bigint, detail text NOT NULL
	);`)
	return err
}

type request struct {
	TeamID         *int64 `json:"team_id"`
	UserID         *int64 `json:"user_id"`
	SubscriptionID int64  `json:"subscription_id"`
	NewEmail       string `json:"new_email"`
	OldEmail       string `json:"old_email"`
	Event          event  `json:"event"`
}

type capture struct {
	kind                   string
	delay                  time.Duration
	userID, subscriptionID *int64
	detail                 string
}

type decision func(*team, request, time.Time) ([]capture, error)

func process(ctx context.Context, tx pgx.Tx, raw json.RawMessage, decide decision) error {
	var job request
	now := jobqueue.Now(ctx)
	if json.Unmarshal(raw, &job) != nil || job.TeamID == nil || *job.TeamID < 0 || now.IsZero() {
		return errors.New("invalid billing request")
	}
	var state team
	// Serialize events for a team. Persist the claim, captured work and worker
	// acknowledgment in one transaction, including duplicate checkout reminders.
	err := tx.QueryRow(ctx, `SELECT snapshot FROM jobbilling_teams WHERE id=$1 FOR UPDATE`, *job.TeamID).Scan(&state)
	if err != nil {
		return err
	}
	captures, err := decide(&state, job, now)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE jobbilling_teams SET snapshot=$2 WHERE id=$1`, *job.TeamID, state)
	if err != nil {
		return err
	}
	for _, c := range captures {
		_, err = tx.Exec(ctx, `INSERT INTO jobbilling_captures(team_id,job_id,kind,available_at,user_id,subscription_id,detail)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, *job.TeamID, jobqueue.JobID(ctx), c.kind, now.Add(c.delay), c.userID, c.subscriptionID, c.detail)
		if err != nil {
			return err
		}
	}
	return nil
}

func SubscriptionInvoiceFailedJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	return process(ctx, tx, raw, invoiceFailed)
}

func VerifyStripeSubscriptionStatusJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	return process(ctx, tx, raw, verifyStatus)
}

func UpdateStripeCustomerEmailJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	return process(ctx, tx, raw, updateEmail)
}

func StripeProcessJob(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	return process(ctx, tx, raw, webhook)
}
