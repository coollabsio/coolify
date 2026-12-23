package jobsync

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

// Coolify publishes numeric versions with optional alpha, beta or rc
// qualifiers and date/build components. A final release outranks all of
// its prereleases. Numeric components compare by value, including 3.10.
func newer(a, b string) bool {
	split := func(s string) []string {
		return strings.FieldsFunc(strings.TrimPrefix(s, "v"), func(c rune) bool { return c == '.' || c == '-' })
	}
	x, y := split(a), split(b)
	for i := 0; i < max(len(x), len(y)); i++ {
		rank := func(parts []string) (int, string) {
			if i >= len(parts) {
				return 3, ""
			}
			switch strings.ToLower(parts[i]) {
			case "alpha":
				return 0, ""
			case "beta":
				return 1, ""
			case "rc":
				return 2, ""
			default:
				return 4, strings.TrimLeft(parts[i], "0")
			}
		}
		left, l := rank(x)
		right, r := rank(y)
		if left != right {
			return left > right
		}
		if len(l) != len(r) {
			return len(l) > len(r)
		}
		if order := cmp.Compare(l, r); order != 0 {
			return order > 0
		}
	}
	return false
}

type component struct {
	Version string `json:"version"`
}
type versions struct {
	Coolify component         `json:"coolify"`
	Helper  component         `json:"helper"`
	Traefik map[string]string `json:"traefik"`
}
type channels map[string]versions

func (c channels) newest(running, channel, previous string) versions {
	rank := map[string]int{"stable": 0, "preview": 1, "nightly": 2}
	stable, _, _ := strings.Cut(running, "-")
	best := c["stable"]
	for _, name := range []string{"preview", "nightly"} {
		v := c[name].Coolify.Version
		followUntilRelease := rank[name] <= rank[previous] && newer(stable, v)
		if (rank[name] <= rank[channel] || followUntilRelease) && v != "" && newer(v, best.Coolify.Version) {
			best = c[name]
		}
	}
	return best
}

type instance struct {
	running, channel, previous, helper, target string
	started                                    *time.Time
	dev, cloud                                 bool
	cached                                     channels
	pins                                       map[string]map[string]component
}

func readInstance(ctx context.Context, tx pgx.Tx) (instance, error) {
	var s instance
	err := tx.QueryRow(ctx, `SELECT running,channel,previous,helper_version,dev,cloud,cached,pins,COALESCE(target,''),started
 FROM jobsync_instance WHERE id=0 FOR UPDATE`).Scan(&s.running, &s.channel, &s.previous, &s.helper, &s.dev, &s.cloud, &s.cached, &s.pins, &s.target, &s.started)
	return s, err
}

func (s instance) versions() versions {
	v := s.cached.newest(s.running, s.channel, s.previous)
	if newer(s.running, v.Coolify.Version) {
		v.Coolify.Version = s.running
	}
	floor := func(value, line, minimum string) string {
		if !strings.HasPrefix(value, strings.TrimPrefix(line, "v")+".") || newer(minimum, value) {
			return minimum
		}
		return value
	}
	for line, pin := range s.pins["helper"] {
		v.Helper.Version = floor(v.Helper.Version, line, pin.Version)
	}
	if v.Traefik == nil {
		v.Traefik = map[string]string{}
	}
	for line, pin := range s.pins["traefik"] {
		v.Traefik[line] = floor(v.Traefik[line], line, pin.Version)
	}
	return v
}

func (s instance) updateHelper(ctx context.Context, tx pgx.Tx, v versions) error {
	if v.Helper.Version == "" || !newer(v.Helper.Version, s.helper) {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE jobsync_instance SET helper_version=$1 WHERE id=0", v.Helper.Version)
	return err
}

func CheckHelperImageJob(ctx context.Context, tx pgx.Tx, _ json.RawMessage) error {
	s, err := readInstance(ctx, tx)
	if err != nil {
		return err
	}
	return s.updateHelper(ctx, tx, s.versions())
}

var coolifyRelease = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-(alpha|beta|rc)\.[0-9]+(\.[0-9]{8}\.[0-9]+)?)?$`)

var numericTarget = regexp.MustCompile(`^[0-9]+\.[0-9]+`)

// An existing update attempt can finish even when the subsequent CDN
// check fails. The status text comes from a fixture, never a remote shell.
func (s instance) outcome(now time.Time, status string) string {
	if strings.TrimSpace(s.target) == "" {
		return ""
	}
	if s.running != "" && (!numericTarget.MatchString(s.target) || !newer(s.target, s.running)) {
		return "finished"
	}
	parts := strings.Split(strings.TrimSpace(status), "|")
	if len(parts) >= 3 {
		written, err := time.Parse(time.RFC3339, strings.TrimSpace(parts[2]))
		if parts[0] == "error" && (s.started == nil || err == nil && !written.Before(s.started.Truncate(time.Second))) {
			return "error"
		}
		if len(parts[0]) == 1 && strings.Contains("12345", parts[0]) && err == nil && now.Sub(written) <= 15*time.Minute {
			return ""
		}
	}
	if s.started == nil || now.Sub(*s.started) > 30*time.Minute {
		return "timeout"
	}
	return ""
}

func CheckForUpdatesJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	s, err := readInstance(ctx, tx)
	if err != nil || s.cloud || s.dev {
		return err
	}
	var reply response
	if err := json.Unmarshal(payload, &reply); err != nil {
		return err
	}
	if result := s.outcome(jobqueue.Now(ctx), reply.UpgradeStatus); result != "" {
		// Locking the instance and committing the notification with the claim
		// prevents a second worker from reporting the same attempt.
		if _, err := tx.Exec(ctx, "UPDATE jobsync_instance SET target=NULL,started=NULL WHERE id=0"); err != nil {
			return err
		}
		if err := capture(ctx, tx, "GeneralNotification", map[string]any{"team_id": 0, "target": s.target, "running": s.running, "result": result}); err != nil {
			return err
		}
	}
	var incoming channels
	if !reply.read(&incoming) {
		return nil
	}
	latest := incoming.newest(s.running, s.channel, s.previous).Coolify.Version
	if !coolifyRelease.MatchString(latest) {
		return nil
	}
	cached := s.cached.newest(s.running, s.channel, s.previous).Coolify.Version
	replace := !newer(cached, latest)
	if replace {
		// Keep the entire snapshot, including component fields this job does not use.
		if _, err := tx.Exec(ctx, "UPDATE jobsync_instance SET cached=$1 WHERE id=0", reply.Body); err != nil {
			return err
		}
		s.cached = incoming
	}
	versions := s.versions()
	if replace {
		if err := s.updateHelper(ctx, tx, versions); err != nil {
			return err
		}
	}
	available := s.channel != "custom" && newer(versions.Coolify.Version, s.running)
	if _, err := tx.Exec(ctx, "UPDATE jobsync_instance SET available=$1 WHERE id=0", available); err != nil {
		return err
	}
	return capture(ctx, tx, "CheckTraefikVersionJob", struct{}{})
}
