package jobmessages

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"

	"app/internal/jobqueue"
	"app/internal/notifications"
	"github.com/jackc/pgx/v5"
)

func Install(ctx context.Context, tx pgx.Tx) error {
	var isolated bool
	if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing' AND current_schema() ~ '^job_pilot_[0-9a-f]{16}$'`).Scan(&isolated); err != nil || !isolated {
		return errors.New("expected an isolated job schema")
	}
	_, err := tx.Exec(ctx, `
CREATE TABLE IF NOT EXISTS jobmessages_users (
    id bigint PRIMARY KEY CHECK(id>=0),
    email text NOT NULL,
    instance_url text NOT NULL DEFAULT 'https://coolify.example.com',
    expiry_minutes integer NOT NULL DEFAULT 60 CHECK(expiry_minutes BETWEEN 1 AND 1440)
);
CREATE TABLE IF NOT EXISTS jobmessages_verifications (
    job_id bigint PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES jobmessages_users(id),
    subject text NOT NULL,
    mail_view text NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS jobmessages_channels (
    team_id bigint NOT NULL CHECK(team_id>=0),
    channel text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    failure_count integer NOT NULL DEFAULT 0 CHECK(failure_count>=0),
    PRIMARY KEY (team_id,channel)
);
CREATE TABLE IF NOT EXISTS jobmessages_requests (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    team_id bigint NOT NULL CHECK(team_id>=0),
    channel text NOT NULL,
    message jsonb NOT NULL,
    responses jsonb NOT NULL,
    tracked boolean NOT NULL DEFAULT false,
    outcome text,
    posts integer,
    auto_disabled boolean,
    job_id bigint
)`)
	return err
}

func SendMessageToDiscordJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return handle(ctx, tx, "Discord", payload)
}

func SendMessageToGotifyJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return handle(ctx, tx, "Gotify", payload)
}

func SendMessageToNtfyJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return handle(ctx, tx, "Ntfy", payload)
}

func SendMessageToPushoverJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return handle(ctx, tx, "Pushover", payload)
}

func SendMessageToSlackJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return handle(ctx, tx, "Slack", payload)
}

func SendMessageToTelegramJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return handle(ctx, tx, "Telegram", payload)
}

func SendWebhookJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	return handle(ctx, tx, "Webhook", payload)
}

// Only fixture identifiers are accepted by the queue. Never put a real message,
// credentials, response body or URL in a job or in its completion record.
func handle(ctx context.Context, tx pgx.Tx, channel string, payload json.RawMessage) error {
	var ref struct {
		Team *int64 `json:"team_id"`
		ID   int64  `json:"request_id"`
	}
	if jsonv2.Unmarshal(payload, &ref, jsonv2.RejectUnknownMembers(true)) != nil || ref.Team == nil || *ref.Team < 0 || ref.ID < 1 || jobqueue.Attempt(ctx) < 1 {
		return errors.New("invalid notification reference")
	}
	var m message
	var scripts []attempt
	var tracked, complete bool
	err := tx.QueryRow(ctx, `
SELECT message,responses,tracked,outcome IS NOT NULL
FROM jobmessages_requests WHERE team_id=$1 AND id=$2 AND channel=$3 FOR UPDATE`, *ref.Team, ref.ID, channel).Scan(&m, &scripts, &tracked, &complete)
	if err != nil {
		return errors.New("notification fixture unavailable")
	}
	if complete {
		return nil
	}
	if len(scripts) == 0 {
		return errors.New("missing scripted reply")
	}
	m.Timestamp = jobqueue.Now(ctx).Unix()
	script := scripts[min(jobqueue.Attempt(ctx), len(scripts))-1]
	// The captures are counted, but only the synthetic notification content is
	// read from the database. All credentials are local placeholders.
	captured, result, err := m.capture(channel, credentials{token: "fixture", user: "recipient"}, script)
	if err != nil {
		return err
	}
	if result == notifications.Retry {
		return errors.New("notification requires retry")
	}

	status := "rejected"
	if len(captured) == 0 {
		status = "blocked"
	}
	disabled := false
	switch result {
	case notifications.Delivered:
		status = "delivered"
	case notifications.ConfigurationFailure:
		status = "configuration_failure"
	}
	if tracked && channel != "Ntfy" && result != notifications.Rejected {
		var count int
		var enabled bool
		err = tx.QueryRow(ctx, `SELECT failure_count,enabled FROM jobmessages_channels
WHERE team_id=$1 AND channel=$2 FOR UPDATE`, *ref.Team, channel).Scan(&count, &enabled)
		if err != nil {
			return errors.New("notification settings unavailable")
		}
		if result == notifications.Delivered {
			count = 0
		} else {
			count++
			if enabled && count >= 3 {
				// TracksDeliveryFailures resets the counter when the enabled flag changes.
				count, enabled, disabled = 0, false, true
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE jobmessages_channels SET failure_count=$1,enabled=$2
WHERE team_id=$3 AND channel=$4`, count, enabled, *ref.Team, channel); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE jobmessages_requests SET outcome=$1,posts=$2,auto_disabled=$3,job_id=$4
WHERE team_id=$5 AND id=$6 AND channel=$7`, status, len(captured), disabled, jobqueue.JobID(ctx), *ref.Team, ref.ID, channel)
	return err
}
