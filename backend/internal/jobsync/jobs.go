// Package jobsync runs update decisions against synthetic PostgreSQL state.
// Jobs receive recorded responses. The effects table captures file and cache
// writes, child job requests and notifications without contacting any host.
package jobsync

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"time"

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
  id bigint PRIMARY KEY DEFAULT 0 CHECK (id=0),
  running text NOT NULL, channel text NOT NULL DEFAULT 'stable', previous text NOT NULL DEFAULT '',
  dev boolean NOT NULL DEFAULT false, cloud boolean NOT NULL DEFAULT false,
  available boolean NOT NULL DEFAULT false, helper_version text NOT NULL DEFAULT '',
  target text, started timestamptz,
  cached jsonb NOT NULL DEFAULT '{}', pins jsonb NOT NULL DEFAULT '{}'
 );
 CREATE TABLE IF NOT EXISTS jobsync_servers (
  id bigint PRIMARY KEY, team_id bigint NOT NULL, proxy text, status text,
  reachable boolean NOT NULL, usable boolean NOT NULL, detected text, outdated jsonb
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
	Status        int             `json:"status"`
	Body          json.RawMessage `json:"body"`
	UpgradeStatus string          `json:"upgrade_status"`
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
	return capture(ctx, tx, "templates", map[string]any{"channel": channel, "fetched_at": jobqueue.Now(ctx).Format(carbonOffset), "templates": templates})
}

type entry struct {
	Tag       string `json:"tag_name"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Published string `json:"published_at"`
}

const (
	carbonISO    = "2006-01-02T15:04:05.000000Z"
	carbonOffset = "2006-01-02T15:04:05-07:00"
)

func PullChangelog(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	var releases []struct {
		Draft      bool
		Name, Body string
		Tag        string `json:"tag_name"`
		Published  string `json:"published_at"`
	}
	var reply response
	if json.Unmarshal(payload, &reply) != nil || !reply.read(&releases) {
		return nil
	}
	groups := map[string][]entry{}
	var months []string
	// PullChangelog caps the response before skipping drafts.
	for _, r := range releases[:min(10, len(releases))] {
		if r.Draft {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, r.Published)
		if err != nil || r.Tag == "" {
			return nil
		}
		month := at.UTC().Format("2006-01")
		if _, ok := groups[month]; !ok {
			months = append(months, month)
		}
		if r.Name == "" || r.Name == "0" {
			r.Name = r.Tag
		}
		if r.Body == "" || r.Body == "0" {
			r.Body = "No release notes available."
		}
		groups[month] = append(groups[month], entry{r.Tag, r.Name, r.Body, at.UTC().Format(carbonISO)})
	}
	for _, month := range months {
		entries := groups[month]
		// PHP sorts by UNIX seconds and preserves the source order for ties.
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].Published[:19] > entries[j].Published[:19] })
		if err := capture(ctx, tx, "changelog", map[string]any{"month": month, "entries": entries, "last_updated": jobqueue.Now(ctx).Format(carbonISO)}); err != nil {
			return err
		}
	}
	return nil
}
