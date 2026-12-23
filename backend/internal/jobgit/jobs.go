// Package jobgit replays GitHub jobs against synthetic application snapshots.
// The worker receives only a fixture ID and team ID. All provider responses
// are fixture inputs. No request leaves the private PostgreSQL schema.
package jobgit

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func isolated(ctx context.Context, tx pgx.Tx) error {
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing'
 AND current_schema() ~ '^job_pilot_[0-9a-f]{16}$'
 AND cardinality(current_schemas(false)) = 1`).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errors.New("expected a private github job fixture")
	}
	return nil
}

func Install(ctx context.Context, tx pgx.Tx) error {
	if err := isolated(ctx, tx); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
 CREATE TABLE IF NOT EXISTS jobgit_fixtures(
  id bigint PRIMARY KEY, team_id bigint NOT NULL, kind text NOT NULL,
  input jsonb NOT NULL CHECK (jsonb_typeof(input)='object'),
  state jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(state)='object')
 );
 CREATE TABLE IF NOT EXISTS jobgit_captures(
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  fixture_id bigint NOT NULL REFERENCES jobgit_fixtures(id),
  job_id bigint NOT NULL, action text NOT NULL, body jsonb NOT NULL
 )`)
	return err
}

type effect struct {
	action string
	body   any
}
type update map[string]any

// Row locking prevents a late sync from overwriting an inactive marker.
// Each capture and state change commits with its queue acknowledgment.
func handle[I, S any](kind string, plan func(I, S, time.Time) (update, []effect, error)) jobqueue.Handler {
	return func(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
		var key struct {
			ID   int64  `json:"fixture_id"`
			Team *int64 `json:"team_id"`
		}
		if jsonv2.Unmarshal(payload, &key, jsonv2.RejectUnknownMembers(true)) != nil || key.ID <= 0 || key.Team == nil || *key.Team < 0 {
			return errors.New("invalid github job request")
		}
		if err := isolated(ctx, tx); err != nil {
			return err
		}
		var input I
		var state S
		err := tx.QueryRow(ctx, `SELECT input,state FROM jobgit_fixtures
   WHERE id=$1 AND team_id=$2 AND kind=$3 FOR UPDATE`, key.ID, *key.Team, kind).Scan(&input, &state)
		if err != nil {
			return err
		}
		changes, steps, err := plan(input, state, jobqueue.Now(ctx))
		if err != nil {
			return err
		}
		for _, step := range steps {
			if _, err := tx.Exec(ctx, `INSERT INTO jobgit_captures(fixture_id,job_id,action,body) VALUES($1,$2,$3,$4)`, key.ID, jobqueue.JobID(ctx), step.action, step.body); err != nil {
				return err
			}
		}
		if len(changes) > 0 {
			_, err = tx.Exec(ctx, `UPDATE jobgit_fixtures SET state=state || $1::jsonb WHERE id=$2 AND team_id=$3 AND kind=$4`, changes, key.ID, *key.Team, kind)
		}
		return err
	}
}

var (
	SyncGithubDeploymentJob         = handle("SyncGithubDeploymentJob", syncDeployment)
	GithubAppPermissionJob          = handle("GithubAppPermissionJob", permissions)
	ProcessGithubPullRequestWebhook = handle("ProcessGithubPullRequestWebhook", webhook)
	ApplicationPullRequestUpdateJob = handle("ApplicationPullRequestUpdateJob", comment)
)

type appResponse struct {
	Permissions map[string]string `json:"permissions"`
	Events      []string          `json:"events"`
	Account     struct {
		Login string `json:"login"`
	} `json:"account"`
}

type appInput struct {
	App            *appResponse `json:"app"`
	InstallationID int64        `json:"installation_id"`
	Installation   *appResponse `json:"installation"`
}

func permissions(in appInput, _ struct{}, _ time.Time) (update, []effect, error) {
	if in.App == nil || in.InstallationID != 0 && in.Installation == nil {
		return nil, nil, errors.New("missing github app or installation response")
	}
	out := update{"deployments": nil, "webhook_events": in.App.Events}
	if in.App.Events == nil {
		out["webhook_events"] = []string{}
	}
	for _, k := range []string{"contents", "metadata", "pull_requests", "administration", "organization_self_hosted_runners", "actions"} {
		out[k] = nil
		if v, ok := in.App.Permissions[k]; ok {
			out[k] = v
		}
	}
	// An app can request deployment access before the installation approves it.
	if in.InstallationID != 0 {
		if v, ok := in.Installation.Permissions["deployments"]; ok {
			out["deployments"] = v
		}
		out["installation_account"] = in.Installation.Account.Login
	}
	return out, nil, nil
}
