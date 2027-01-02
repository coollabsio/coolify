package servers

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"log"
	"slices"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/sqltext"
	"app/models"
)

func init() { live.Register("ServerManagerJob", manage) }

const serverBatch = 500

// managed is a server with the settings that decide which checks are due.
type managed struct {
	serverstate.Server
	transferred, cloudMachine, autoUpdates, imageScan bool
	timezone, storageCron, patchCron                  string
}

func (s *managed) sentinelEnabled() bool { return !s.transferred && s.SentinelEnabled() }

type manager struct {
	*serverstate.Env
	now  time.Time
	zone *time.Location
	// The frequency of the connection checks.
	frequency string
}

// manage runs each minute and starts the checks that are due for each server.
func manage(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	m := &manager{Env: d.ServerEnv(), now: d.Now(), frequency: "* * * * *"}
	if m.Cloud {
		m.frequency = "*/5 * * * *"
	}
	zone, err := models.Value[models.InstanceSettings, string](d.Write.Context(ctx), "instance_timezone", "id=0")
	if err != nil {
		return err
	}
	m.zone = cmp.Or(apiwrite.Timezone(zone), time.UTC)
	providers, err := m.cronDue(ctx, "*/5 * * * *", m.zone, "server-cloud-provider-status-checks")
	if err != nil {
		return err
	}
	connections, err := m.cronDue(ctx, m.frequency, m.zone, "server-connection-checks")
	if err != nil {
		return err
	}
	for after := int64(-1); ; {
		servers, err := m.batch(ctx, after)
		if err != nil {
			return err
		}
		if providers {
			for _, s := range servers {
				if s.cloudMachine && !s.transferred {
					if err := m.start(ctx, "ServerCloudProviderStatusCheckJob", s); err != nil {
						return err
					}
				}
			}
		}
		full := len(servers) == serverBatch
		if len(servers) > 0 {
			after = servers[len(servers)-1].ID
		}
		servers = slices.DeleteFunc(servers, func(s *managed) bool { return s.HasPlaceholderIP() })
		if connections {
			for _, s := range servers {
				if s.sentinelEnabled() && s.SentinelLive(m.now) && s.Settings.Reachable && s.Settings.Usable || m.backoff(s) {
					continue
				}
				m.report(s, m.start(ctx, "ServerConnectionCheckJob", s))
			}
		}
		for _, s := range servers {
			m.report(s, m.tasks(ctx, s))
		}
		m.digests(ctx, servers)
		if !full {
			return ctx.Err()
		}
	}
}

// batch reads the next servers. On Cloud a team must have paid.
func (m *manager) batch(ctx context.Context, after int64) ([]*managed, error) {
	paid := sqltext.SQL("")
	if m.Cloud {
		paid = `AND (s.team_id = 0 OR EXISTS (SELECT 1 FROM teams o JOIN subscriptions p ON p.team_id = o.id WHERE o.id = s.team_id AND p.stripe_invoice_paid))`
	}
	rows, err := m.DB.QueryContext(ctx, `SELECT s.id, s.uuid, s.team_id, s.ip, s.unreachable_count, s.sentinel_updated_at,
			COALESCE(s.server_metadata::jsonb #>> '{transfer,status}' = 'transferred', false),
			(COALESCE(s.hetzner_server_id, 0)::text <> '0' OR COALESCE(s.vultr_instance_id::text, '') NOT IN ('', '0') OR COALESCE(s.digitalocean_droplet_id::text, '') NOT IN ('', '0')
				OR COALESCE(s.hostinger_virtual_machine_id::text, '') NOT IN ('', '0')) AND EXISTS (SELECT 1 FROM cloud_provider_tokens c WHERE c.id = s.cloud_provider_token_id),
			t.is_reachable, t.is_usable, t.force_disabled, COALESCE(t.server_role, CASE WHEN t.is_build_server THEN 'build' ELSE 'both' END),
			t.is_swarm_manager, t.is_swarm_worker, t.is_build_server_sentinel_enabled, t.is_sentinel_pull_enabled, t.sentinel_push_interval_seconds,
			COALESCE(t.is_auto_security_updates_enabled, false), COALESCE(t.is_image_scan_enabled, false),
			COALESCE(t.server_timezone, ''), t.server_disk_usage_check_frequency, COALESCE(t.patch_check_frequency, '')
		FROM servers s JOIN server_settings t ON t.server_id = s.id WHERE s.id > $1 AND s.deleted_at IS NULL `+paid+` ORDER BY s.id LIMIT `+sqltext.Int(serverBatch), after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var servers []*managed
	for rows.Next() {
		s := &managed{Server: serverstate.Server{Server: &remote.Server{}}}
		if err := rows.Scan(&s.ID, &s.UUID, &s.TeamID, &s.IP, &s.Unreachable, &s.SentinelUpdated, &s.transferred, &s.cloudMachine,
			&s.Settings.Reachable, &s.Settings.Usable, &s.Settings.ForceDisabled, &s.Role, &s.SwarmManager, &s.SwarmWorker, &s.BuildSentinel,
			&s.SentinelPull, &s.SentinelPushInterval, &s.autoUpdates, &s.imageScan, &s.timezone, &s.storageCron, &s.patchCron); err != nil {
			return nil, err
		}
		servers = append(servers, s)
	}
	return servers, rows.Err()
}

func (m *manager) start(ctx context.Context, job string, s *managed) error {
	return m.Push(ctx, `App\Jobs\`+job, handoff.Args{"server": handoff.Model("Server", s.ID)})
}

// report logs an error, which must not stop the checks of the other servers.
func (m *manager) report(s *managed, err error) {
	if err != nil {
		log.Printf("live: cannot start the checks of server %d: %v", s.ID, err)
	}
}

// backoff checks a server less often the longer it is unreachable. The id spreads the checks over the runs.
func (m *manager) backoff(s *managed) bool {
	interval := 12
	switch {
	case s.Unreachable <= 2:
		return false
	case s.Unreachable <= 5:
		interval = 3
	case s.Unreachable <= 11:
		interval = 6
	}
	cycle := m.now.UTC().Minute()
	if m.Cloud {
		cycle /= 5
	}
	return (cycle+int(crc32.ChecksumIEEE([]byte(strconv.FormatInt(s.ID, 10)))))%interval != 0
}

func (m *manager) tasks(ctx context.Context, s *managed) error {
	zone := cmp.Or(apiwrite.Timezone(s.timezone), time.UTC)
	id := strconv.FormatInt(s.ID, 10)
	// due starts the job when its schedule is due.
	due := func(cron, key, job string) error {
		run, err := m.cronDue(ctx, cron, zone, key+id)
		if err != nil || !run {
			return err
		}
		return m.start(ctx, job, s)
	}
	silent := s.SentinelUpdated.Before(m.now.Add(-s.SentinelWait()))
	if silent && !s.IsBuild() && !s.SwarmWorker {
		run, err := m.cronDue(ctx, m.frequency, zone, "server-check:"+id)
		if err != nil {
			return err
		}
		if run && !m.backoff(s) {
			if err := m.start(ctx, "ServerCheckJob", s); err != nil {
				return err
			}
		}
	}
	if s.sentinelEnabled() {
		_, reported, err := m.Cache.Get(ctx, "sentinel:reported-version:"+id)
		if err != nil {
			return err
		}
		if !reported {
			run, err := m.cronDue(ctx, fmt.Sprintf("%d * * * *", s.ID%60), zone, "sentinel-version-check-v2:"+id)
			if err != nil {
				return err
			}
			if run && m.Functional(&s.Server) {
				if err := m.start(ctx, "CheckAndStartSentinelJob", s); err != nil {
					return err
				}
			}
		}
		if s.SentinelPull && m.Functional(&s.Server) {
			// The slack keeps a 60 second interval when this job starts a little early.
			spacing := time.Duration(max(60, s.SentinelPushInterval)-10) * time.Second
			run, err := m.Cache.Add(ctx, "sentinel:pull-due:"+id, "1", spacing)
			if err != nil {
				return err
			}
			if run {
				if err := m.start(ctx, "PullSentinelReportJob", s); err != nil {
					return err
				}
			}
		}
	}
	if silent {
		if err := due(s.storageCron, "server-storage-check:", "ServerStorageCheckJob"); err != nil {
			return err
		}
	}
	if err := due(patchCron(s), "server-patch-check-v2:", "ServerPatchCheckJob"); err != nil {
		return err
	}
	if s.autoUpdates {
		if err := due(fmt.Sprintf("%d * * * *", (s.ID+30)%60), "server-auto-security-updates-check:", "ServerAutoSecurityUpdatesCheckJob"); err != nil {
			return err
		}
	}
	if s.imageScan && !s.transferred && m.Functional(&s.Server) {
		return due(fmt.Sprintf("%d %d * * *", s.ID%60, 2+s.ID%180/60), "image-rescan:", "ImageRescanJob")
	}
	return nil
}

// patchCron is by default a stable time for each server on Sunday, after the hours in which clocks change.
func patchCron(s *managed) string {
	if apiwrite.Blank(s.patchCron) {
		slot := s.ID % (20 * 60)
		return fmt.Sprintf("%d %d * * 0", slot%60, 4+slot/60)
	}
	return s.patchCron
}

// digests starts one image vulnerability digest per team and day.
func (m *manager) digests(ctx context.Context, servers []*managed) {
	done := map[int64]bool{}
	for _, s := range servers {
		if !s.imageScan || s.transferred || done[s.TeamID] {
			continue
		}
		done[s.TeamID] = true
		slot := s.TeamID % 120
		run, err := m.cronDue(ctx, fmt.Sprintf("%d %d * * *", slot%60, 6+slot/60), m.zone, "image-scan-digest:"+strconv.FormatInt(s.TeamID, 10))
		if err == nil && run {
			err = m.Push(ctx, `App\Jobs\ImageScanDigestJob`, handoff.Args{"team": handoff.Model("Team", s.TeamID)})
		}
		if err != nil {
			log.Printf("live: cannot start the image scan digest of team %d: %v", s.TeamID, err)
		}
	}
}
