package jobdispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

type flags struct {
	Paid             bool       `json:"stripe_invoice_paid"`
	Placeholder      bool       `json:"placeholder_ip"`
	Transferred      bool       `json:"transferred"`
	ProviderResource bool       `json:"has_provider_resource"`
	ProviderToken    bool       `json:"has_provider_token"`
	Reachable        bool       `json:"is_reachable"`
	Usable           bool       `json:"is_usable"`
	Disabled         bool       `json:"force_disabled"`
	Build            bool       `json:"is_build_server"`
	Worker           bool       `json:"is_swarm_worker"`
	Unreachable      int        `json:"unreachable_count"`
	Timezone         string     `json:"server_timezone"`
	Sentinel         bool       `json:"is_sentinel_enabled"`
	ReportedVersion  bool       `json:"reported_version"`
	Pull             bool       `json:"is_sentinel_pull_enabled"`
	PushSeconds      int        `json:"sentinel_push_interval_seconds"`
	Updated          *time.Time `json:"sentinel_updated_at"`
	Storage          string     `json:"server_disk_usage_check_frequency"`
	Patch            string     `json:"patch_check_frequency"`
	Security         bool       `json:"is_auto_security_updates_enabled"`
	Scan             bool       `json:"is_image_scan_enabled"`
	Cleanup          string     `json:"docker_cleanup_frequency"`
	DeleteVolumes    bool       `json:"delete_unused_volumes"`
	DeleteNetworks   bool       `json:"delete_unused_networks"`
}

type server struct {
	id, team int64
	flags
}

func (s server) functional() bool     { return s.Reachable && s.Usable && !s.Disabled && !s.Placeholder }
func (s server) paid(cloud bool) bool { return !cloud || s.team == 0 || s.Paid }

func (s server) backoff(now time.Time, cloud bool) bool {
	interval := 1
	switch {
	case s.Unreachable >= 12:
		interval = 12
	case s.Unreachable >= 6:
		interval = 6
	case s.Unreachable >= 3:
		interval = 3
	default:
		return false
	}
	cycle := now.Minute()
	if cloud {
		cycle /= 5
	}
	hash := crc32.ChecksumIEEE([]byte(strconv.FormatInt(s.id, 10)))
	return (uint64(cycle)+uint64(hash))%uint64(interval) != 0
}

// Unlike scheduled resources, the server manager seeds the clock on a cold
// miss and catches up a missed tick on its next run. Cache entries live 30 days.
func (r run) tick(ctx context.Context, tx pgx.Tx, t target, frequency string, zone *time.Location) (bool, error) {
	schedule, _ := parse(frequency)
	if schedule == nil {
		return false, nil
	}
	last, err := t.last(ctx, tx)
	if err != nil {
		return false, err
	}
	if last.IsZero() || r.now.Sub(last) >= 30*24*time.Hour {
		last = r.now.Truncate(time.Minute).Add(-time.Second)
	}
	next := schedule.Next(last.In(zone))
	claimed, err := t.claim(ctx, tx, r.now)
	return claimed && !next.IsZero() && !next.After(r.now), err
}

// ServerManager captures the provider, connection and per-server work plus
// one image digest per team, using the worker's frozen clock throughout.
func ServerManager(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	r, err := begin(ctx, tx, payload)
	if err != nil {
		return err
	}
	zone := location(r.Timezone)
	frequency := "* * * * *"
	if r.Cloud {
		frequency = "*/5 * * * *"
	}
	providers, err := r.tick(ctx, tx, target{kind: "provider-checks"}, "*/5 * * * *", zone)
	if err != nil {
		return err
	}
	connections, err := r.tick(ctx, tx, target{kind: "connection-checks"}, frequency, zone)
	if err != nil {
		return err
	}
	for _, s := range r.servers {
		if providers && s.paid(r.Cloud) && s.ProviderResource && s.ProviderToken && !s.Transferred {
			if err := (target{"ServerCloudProviderStatusCheckJob", s.team, s.id}).record(ctx, tx, r.now, "", nil); err != nil {
				return err
			}
		}
	}
	for _, s := range r.servers {
		if !connections || !s.paid(r.Cloud) || s.Placeholder || s.backoff(r.now, r.Cloud) {
			continue
		}
		if s.Sentinel && s.Reachable && s.Usable && (s.Updated == nil || s.Updated.After(s.threshold(r.now))) {
			continue
		}
		if err := (target{"ServerConnectionCheckJob", s.team, s.id}).record(ctx, tx, r.now, "", nil); err != nil {
			return err
		}
	}
	teams := map[int64]bool{}
	for _, s := range r.servers {
		if !s.paid(r.Cloud) || s.Placeholder {
			continue
		}
		if err := r.serverChecks(ctx, tx, s, frequency); err != nil {
			return err
		}
	}
	for _, s := range r.servers {
		if !s.paid(r.Cloud) || s.Placeholder || s.Transferred || !s.Scan || teams[s.team] {
			continue
		}
		teams[s.team] = true
		t := target{"ImageScanDigestJob", s.team, s.team}
		cron := fmt.Sprintf("%d %d * * *", s.team%60, 6+s.team%120/60)
		if ok, err := r.tick(ctx, tx, t, cron, zone); err != nil {
			return err
		} else if ok {
			if err := t.record(ctx, tx, r.now, "", nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s server) threshold(now time.Time) time.Time {
	return now.Add(-time.Duration(max(120, s.PushSeconds*3)) * time.Second)
}

func (r run) serverChecks(ctx context.Context, tx pgx.Tx, s server, frequency string) error {
	zone := location(s.Timezone)
	if s.Timezone == "" {
		zone = location(r.Timezone)
	}
	stale := s.Updated != nil && s.Updated.Before(s.threshold(r.now))
	if s.Storage == "" {
		s.Storage = "0 23 * * *"
	}
	if s.Patch == "" {
		s.Patch = fmt.Sprintf("%d %d * * 0", s.id%60, 4+s.id%1200/60)
	}
	// The PHP manager consumes a due check even during backoff or when
	// the server is unavailable. Keep eligibility separate from publishing.
	check := func(kind, frequency string, dispatch bool) error {
		t := target{kind, s.team, s.id}
		ready, err := r.tick(ctx, tx, t, frequency, zone)
		if err != nil || !ready || !dispatch {
			return err
		}
		return t.record(ctx, tx, r.now, "", nil)
	}
	if stale && !s.Worker && !s.Build {
		if err := check("ServerCheckJob", frequency, !s.backoff(r.now, r.Cloud)); err != nil {
			return err
		}
	}
	if s.Sentinel && !s.ReportedVersion {
		if err := check("CheckAndStartSentinelJob", fmt.Sprintf("%d * * * *", s.id%60), s.functional()); err != nil {
			return err
		}
	}
	if s.Pull && s.Sentinel && s.functional() {
		t := target{"PullSentinelReportJob", s.team, s.id}
		last, err := t.last(ctx, tx)
		if err != nil {
			return err
		}
		if r.now.Sub(last) >= time.Duration(max(60, s.PushSeconds)-10)*time.Second {
			pull := occurrence{target: t, at: r.now}
			if err := pull.capture(ctx, tx); err != nil {
				return err
			}
		}
	}
	if stale {
		if err := check("ServerStorageCheckJob", s.Storage, true); err != nil {
			return err
		}
	}
	if err := check("ServerPatchCheckJob", s.Patch, true); err != nil {
		return err
	}
	if s.Security {
		if err := check("ServerAutoSecurityUpdatesCheckJob", fmt.Sprintf("%d * * * *", (s.id+30)%60), true); err != nil {
			return err
		}
	}
	if s.Scan && !s.Transferred && s.functional() {
		return check("ImageRescanJob", fmt.Sprintf("%d %d * * *", s.id%60, 2+s.id%180/60), true)
	}
	return nil
}
