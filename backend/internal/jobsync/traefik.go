package jobsync

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
)

func CheckTraefikVersionJob(ctx context.Context, tx pgx.Tx, _ json.RawMessage) error {
	_, err := tx.Exec(ctx, `UPDATE jobsync_servers SET detected=NULL,outdated=NULL
 WHERE proxy IS DISTINCT FROM 'TRAEFIK' AND (detected IS NOT NULL OR outdated IS NOT NULL)`)
	if err != nil {
		return err
	}
	s, err := readInstance(ctx, tx)
	if err != nil {
		return err
	}
	branches := s.versions().Traefik
	if len(branches) == 0 {
		return nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO jobsync_effects(job_id,kind,payload)
 SELECT $1,'CheckTraefikVersionForServerJob',jsonb_build_object('server_id',id,'team_id',team_id,'branches',$2::jsonb)
 FROM jobsync_servers WHERE proxy='TRAEFIK' AND reachable AND usable ORDER BY id`, jobqueue.JobID(ctx), branches)
	return err
}

// Version, Label and Image hold the captured SSH responses, not commands.
type probe struct {
	Server                *int64            `json:"server_id"`
	Team                  *int64            `json:"team_id"`
	Branches              map[string]string `json:"branches"`
	Version, Label, Image string
}

type outdated struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	Type    string `json:"type"`
	Target  string `json:"upgrade_target,omitempty"`
	Checked string `json:"checked_at"`
}

var (
	ociVersion   = regexp.MustCompile(`[0-9]+\.[0-9]+\.[0-9]+`)
	imageVersion = regexp.MustCompile(`(?i)traefik:(v?[0-9]+\.[0-9]+(\.[0-9]+)?|latest)`)
)

func (p probe) inspect(now time.Time) (string, *outdated) {
	detected := strings.TrimSpace(p.Version)
	if detected == "" {
		detected = ociVersion.FindString(p.Label)
	}
	if detected == "" {
		if m := imageVersion.FindStringSubmatch(p.Image); m != nil {
			detected = m[1]
		}
	}
	current := strings.TrimLeft(detected, "v")
	if !release.MatchString(current) || strings.TrimSpace(p.Image) == "" || strings.Contains(strings.ToLower(p.Image), ":latest") {
		return detected, nil
	}
	branch := "v" + current[:strings.LastIndexByte(current, '.')]
	info := &outdated{Current: current, Checked: now.Format(carbonOffset)}
	// Any newer branch takes precedence over a patch on the current line.
	for name, version := range p.Branches {
		if newer(name, branch) && newer(version, info.Latest) {
			info.Type = "minor_upgrade"
			info.Target = name
			info.Latest = strings.TrimLeft(version, "v")
		}
	}
	if info.Target != "" {
		return detected, info
	}
	if latest := strings.TrimLeft(p.Branches[branch], "v"); newer(latest, current) {
		info.Type = "patch_update"
		info.Latest = latest
		return detected, info
	}
	return detected, nil
}

func (o *outdated) notify(previous *outdated) bool {
	if o == nil {
		return false
	}
	if previous == nil || o.Type != previous.Type {
		return true
	}
	if o.Type == "minor_upgrade" {
		return o.Target != previous.Target
	}
	return o.Latest != previous.Latest
}

func CheckTraefikVersionForServerJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	var p probe
	if json.Unmarshal(payload, &p) != nil || p.Server == nil || p.Team == nil {
		return errors.New("expected a scoped proxy probe")
	}
	var active bool
	var previous *outdated
	if err := tx.QueryRow(ctx, `SELECT COALESCE(proxy='TRAEFIK' AND status='running',false),outdated
 FROM jobsync_servers WHERE id=$1 AND team_id=$2 FOR UPDATE`, *p.Server, *p.Team).Scan(&active, &previous); err != nil {
		return err
	}
	var detected string
	var warning *outdated
	if active {
		detected, warning = p.inspect(jobqueue.Now(ctx))
	}
	_, err := tx.Exec(ctx, `UPDATE jobsync_servers SET detected=NULLIF($1,''),outdated=$2
 WHERE id=$3 AND team_id=$4`, detected, warning, *p.Server, *p.Team)
	if err != nil || !active {
		return err
	}
	if warning.notify(previous) {
		if err := capture(ctx, tx, "TraefikVersionOutdated", map[string]any{"team_id": *p.Team, "server_id": *p.Server, "info": warning}); err != nil {
			return err
		}
	}
	return capture(ctx, tx, "ProxyStatusChangedUI", map[string]any{"team_id": *p.Team})
}
