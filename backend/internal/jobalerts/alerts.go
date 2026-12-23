// Package jobalerts captures webhook and mail requests for the isolated job
// worker. Recipients and notification content come from synthetic rows only.
// No API token values, provider credentials or live transports are needed.
package jobalerts

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/jobqueue"

	"github.com/jackc/pgx/v5"
)

// Install runs inside the private job_pilot schema selected by jobqueue.
// Resource rows are snapshots after a status check. A transition from a
// nonblank, non-exited state sets stopped_at. Recovery clears it.
func Install(ctx context.Context, tx pgx.Tx) error {
	var isolated bool
	if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing' AND
		current_schema() ~ '^job_pilot_[a-f0-9]{16}$'`).Scan(&isolated); err != nil || !isolated {
		return errors.New("expected isolated job fixture")
	}
	_, err := tx.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS jobalerts_teams (
			id bigint PRIMARY KEY, base_url text NOT NULL,
			token_alerts boolean NOT NULL DEFAULT true, stop_alerts boolean NOT NULL DEFAULT true
		);
		CREATE TABLE IF NOT EXISTS jobalerts_members (
			team_id bigint REFERENCES jobalerts_teams, user_id bigint, PRIMARY KEY(team_id,user_id)
		);
		CREATE TABLE IF NOT EXISTS jobalerts_tokens (
			id bigint PRIMARY KEY, team_id bigint, tokenable_id bigint NOT NULL, tokenable_type text NOT NULL,
			name text NOT NULL, created_at timestamptz NOT NULL, expires_at timestamptz, warned_at timestamptz
		);
		CREATE TABLE IF NOT EXISTS jobalerts_resources (
			kind text, id bigint, PRIMARY KEY(kind,id), team_id bigint REFERENCES jobalerts_teams,
			name text NOT NULL, uuid text NOT NULL, fqdn text,
			project text NOT NULL, project_uuid text NOT NULL, environment text NOT NULL, environment_uuid text NOT NULL,
			parent_id bigint, pull_request_id bigint NOT NULL DEFAULT 0,
			status text, stopped_at timestamptz, expected_until timestamptz,
			restart_limit_reached boolean NOT NULL DEFAULT false, notified_at timestamptz
		);
		CREATE TABLE IF NOT EXISTS jobalerts_deployments (
			application_id bigint NOT NULL, pull_request_id bigint NOT NULL, status text NOT NULL
		);
		CREATE TABLE IF NOT EXISTS jobalerts_checkouts (
			id bigint PRIMARY KEY, email text NOT NULL, checkout_url text NOT NULL
		);
		CREATE TABLE IF NOT EXISTS jobalerts_captures (
			id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			team_id bigint REFERENCES jobalerts_teams, channel text NOT NULL,
			body jsonb NOT NULL
		);`)
	return err
}

type input struct {
	Now  time.Time `json:"now,omitzero"`
	Type string    `json:"type"`
	ID   int64     `json:"id"`
}

func decode(ctx context.Context, raw json.RawMessage) (input, error) {
	var job input
	if jsonv2.Unmarshal(raw, &job, jsonv2.RejectUnknownMembers(true)) != nil {
		return input{}, errors.New("invalid alert fixture")
	}
	if now := jobqueue.Now(ctx); !now.IsZero() {
		job.Now = now
	}
	if job.Now.IsZero() {
		return input{}, errors.New("expected an alert fixture with a timestamp")
	}
	job.Now = job.Now.UTC()
	return job, nil
}

// ApiTokenExpirationWarning marks every due token in the same transaction as
// its captured notification. PHP marks it even when the team has no channel.
func ApiTokenExpirationWarning(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	job, err := decode(ctx, raw)
	if err != nil {
		return err
	}
	// PHP skips a falsy team_id, including the root team's string "0".
	rows, err := tx.Query(ctx, `
		WITH warned AS (UPDATE jobalerts_tokens AS token SET warned_at=$1
		FROM jobalerts_teams AS team JOIN jobalerts_members AS member ON member.team_id=team.id
		WHERE token.team_id=team.id AND team.id<>0 AND member.user_id=token.tokenable_id
		AND token.tokenable_type='App\Models\User' AND token.warned_at IS NULL
		AND token.expires_at > $1 AND token.expires_at <= $2
		AND (token.expires_at-token.created_at > interval '168 hours' OR token.expires_at <= $3)
		RETURNING token.id,token.team_id,token.name,token.expires_at,team.base_url,team.token_alerts)
		SELECT team_id,name,expires_at,base_url FROM warned WHERE token_alerts ORDER BY id`,
		job.Now, job.Now.Add(7*24*time.Hour), job.Now.Add(24*time.Hour))
	if err != nil {
		return err
	}
	type warning struct {
		team   int64
		name   string
		expiry time.Time
		base   string
	}
	warnings, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (warning, error) {
		var w warning
		err := row.Scan(&w.team, &w.name, &w.expiry, &w.base)
		return w, err
	})
	if err != nil {
		return err
	}
	for _, w := range warnings {
		expiry := w.expiry.UTC().Format(time.DateTime)
		body := map[string]any{
			"success": false, "event": "api_token_expiring",
			"message":    fmt.Sprintf("API token '%s' expires on %s. Rotate this token before it expires to avoid API outages.", w.name, expiry),
			"token_name": w.name, "expires_at": expiry, "url": w.base + "/security/api-tokens",
		}
		if _, err := tx.Exec(ctx, `INSERT INTO jobalerts_captures(team_id,channel,body) VALUES($1,'webhook',$2)`, w.team, body); err != nil {
			return err
		}
	}
	return nil
}

const confirmationDelay = 120 * time.Second

// StopConfirmation builds the delayed check used by
// dispatchForStopped. expectedUntil is the stop timeout plus five minutes
// after Coolify initiated a stop. The caller persists the status snapshot.
func StopConfirmation(kind string, id int64, before, after string, now, expectedUntil time.Time) (jobqueue.Job, bool) {
	if !resourceKind(kind) || id < 1 || now.IsZero() || strings.TrimSpace(before) == "" ||
		strings.HasPrefix(before, "exited") || !strings.HasPrefix(after, "exited") || expectedUntil.After(now) {
		return jobqueue.Job{}, false
	}
	payload, _ := json.Marshal(input{Type: kind, ID: id})
	return jobqueue.Job{
		Kind: "NotifyResourceStoppedJob", Key: fmt.Sprintf("%s:%d:%d", kind, id, now.UnixNano()),
		AvailableAt: now.Add(confirmationDelay), Payload: payload, MaxAttempts: 1,
	}, true
}

func resourceKind(kind string) bool {
	switch kind {
	case "application", "preview", "service_application", "service_database", "database":
		return true
	}
	return false
}

// NotifyResourceStopped runs after the 120 second confirmation delay. Check
// the current snapshot again and claim the resource's 15 minute throttle.
// Previews use their parent application name, UUID and team. Service parts
// link to the parent service. The webhook always identifies the stopped part.
func NotifyResourceStopped(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	job, err := decode(ctx, raw)
	if err != nil {
		return err
	}
	if !resourceKind(job.Type) || job.ID < 1 {
		return errors.New("invalid resource identity")
	}
	var team, pr int64
	var name, uuid, project, projectUUID, environment, envUUID, linkUUID, base string
	var fqdn *string
	err = tx.QueryRow(ctx, `
		UPDATE jobalerts_resources AS r SET notified_at=$3
		FROM jobalerts_teams AS t, jobalerts_resources AS owner
		WHERE owner.team_id=t.id AND r.team_id=t.id
		AND owner.kind=CASE WHEN r.kind='preview' THEN 'application'
			WHEN r.kind IN ('service_database','service_application') THEN 'service' ELSE r.kind END
		AND owner.id=CASE WHEN r.kind IN ('application','database') THEN r.id ELSE r.parent_id END
		AND t.stop_alerts AND r.kind=$1 AND r.id=$2
		AND r.status LIKE 'exited%' AND r.stopped_at <= $4 AND NOT r.restart_limit_reached
		AND (r.expected_until IS NULL OR r.expected_until <= $3)
		AND (r.notified_at IS NULL OR r.notified_at < $5)
		AND (r.kind NOT IN ('application','preview') OR NOT EXISTS (
			SELECT FROM jobalerts_deployments d WHERE d.status IN ('queued','in_progress')
			AND d.application_id=owner.id
			AND d.pull_request_id=CASE WHEN r.kind='application' THEN 0 ELSE r.pull_request_id END
		))
		RETURNING t.id,CASE WHEN r.kind='preview' THEN owner.name ELSE r.name END,r.uuid,
			owner.project,owner.project_uuid,owner.environment,owner.environment_uuid,owner.uuid,
			t.base_url,r.pull_request_id,r.fqdn`, job.Type, job.ID, job.Now, job.Now.Add(-confirmationDelay), job.Now.Add(-15*time.Minute)).
		Scan(&team, &name, &uuid, &project, &projectUUID, &environment, &envUUID, &linkUUID, &base, &pr, &fqdn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	kind := job.Type
	switch kind {
	case "preview":
		name += fmt.Sprintf(" PR #%d", pr)
		kind = "application"
	case "service_application", "service_database":
		kind = "service"
	}
	if fqdn != nil {
		first, _, _ := strings.Cut(*fqdn, ",")
		fqdn = &first
	}
	body := map[string]any{
		"success": false, "message": "Resource stopped", "event": "status_changed", "status": "exited",
		"application_name": name, "application_uuid": uuid, "resource_name": name, "resource_uuid": uuid,
		"url":     fmt.Sprintf("%s/project/%s/environment/%s/%s/%s", base, projectUUID, envUUID, kind, linkUUID),
		"project": project, "environment": environment, "fqdn": fqdn,
	}
	_, err = tx.Exec(ctx, `INSERT INTO jobalerts_captures(team_id,channel,body) VALUES($1,'webhook',$2)`, team, body)
	return err
}

// SubscriptionCheckoutReminder resolves a synthetic checkout, including the
// recipient and URL, by ID. The queued body carries no billing information.
func SubscriptionCheckoutReminder(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	job, err := decode(ctx, raw)
	if err != nil {
		return err
	}
	if job.ID < 1 {
		return errors.New("missing checkout ID")
	}
	result, err := tx.Exec(ctx, `
		INSERT INTO jobalerts_captures(channel,body)
		SELECT 'mail',jsonb_build_object('to',email,'subject','Coolify: Finish subscribing to Coolify Cloud',
			'view','emails.subscription-checkout-reminder','data',jsonb_build_object('checkoutUrl',checkout_url))
		FROM jobalerts_checkouts WHERE id=$1`, job.ID)
	if err == nil && result.RowsAffected() == 0 {
		return errors.New("checkout fixture missing")
	}
	return err
}
