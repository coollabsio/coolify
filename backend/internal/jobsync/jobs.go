// Package jobsync runs PullTemplatesFromCDN against synthetic PostgreSQL state. The job receives a recorded
// response, and the effects table captures the bundle. The live job stays in PHP, because it stores a PHP array in
// the shared cache.
package jobsync

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func Install(ctx context.Context, tx pgx.Tx) error {
	var isolated bool
	if err := tx.QueryRow(ctx, `SELECT current_database()='coolify_testing' AND
 current_schema() ~ '^job_pilot_[a-f0-9]{16}$'`).Scan(&isolated); err != nil || !isolated {
		return errors.New("expected isolated job fixture")
	}
	_, err := tx.Exec(ctx, `
 CREATE TABLE IF NOT EXISTS jobsync_instance (
  id bigint PRIMARY KEY DEFAULT 0 CHECK (id=0), running text NOT NULL, dev boolean NOT NULL DEFAULT false
 );
 CREATE TABLE IF NOT EXISTS jobsync_effects (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  job_id bigint NOT NULL REFERENCES pilot_jobs(id), kind text NOT NULL, payload jsonb NOT NULL
 )`)
	return err
}

func capture(ctx context.Context, tx pgx.Tx, kind string, payload any) error {
	_, err := tx.Exec(ctx, "INSERT INTO jobsync_effects(job_id,kind,payload) VALUES ($1,$2,$3)", jobqueue.JobID(ctx), kind, payload)
	return err
}

// The synthetic response records the final HTTP result after retries.
type response struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

func (r response) read(value any) bool {
	return r.Status >= 200 && r.Status < 300 && json.Unmarshal(r.Body, value) == nil
}

var (
	release = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	preview = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-(beta|rc)\.[0-9]+$`)
	nightly = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-(alpha\.[0-9]+|(alpha|beta|rc)\.[0-9]+\.[0-9]{8}\.[0-9]+)$`)
)

func templateChannel(version string) string {
	switch {
	case release.MatchString(version):
		return "stable"
	case preview.MatchString(version):
		return "preview"
	case nightly.MatchString(version):
		return "nightly"
	default:
		return ""
	}
}

func PullTemplatesFromCDN(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	var running string
	var dev bool
	if err := tx.QueryRow(ctx, "SELECT running,dev FROM jobsync_instance WHERE id=0").Scan(&running, &dev); err != nil {
		return err
	}
	channel := templateChannel(running)
	if dev || channel == "" {
		return nil
	}
	var templates map[string]json.RawMessage
	var reply response
	if json.Unmarshal(payload, &reply) != nil || !reply.read(&templates) || len(templates) == 0 {
		return nil
	}
	// PHP decodes objects keyed by 0..n-1 as lists and rejects them.
	list := true
	for i := range len(templates) {
		if _, ok := templates[strconv.Itoa(i)]; !ok {
			list = false
			break
		}
	}
	if list {
		return nil
	}
	// The captured bundle represents both the local file and the shared cache.
	return capture(ctx, tx, "templates", map[string]any{"channel": channel, "fetched_at": jobqueue.Now(ctx).Format("2006-01-02T15:04:05-07:00"), "templates": templates})
}
