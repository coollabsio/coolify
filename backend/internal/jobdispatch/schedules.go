package jobdispatch

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type occurrence struct {
	target
	at      time.Time
	skip    string
	payload map[string]bool
}

// ScheduledManager captures the newest due schedule for each enabled
// resource. For a stopped application or unusable server, consume the same
// slot as the PHP scheduler without producing a runnable delivery.
func ScheduledManager(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	r, err := begin(ctx, tx, payload)
	if err != nil {
		return err
	}
	switch r.Type {
	case "", "backups", "tasks", "volume-backups", "docker-cleanups":
	default:
		return errors.New("unknown schedule type")
	}
	servers := make(map[int64]server, len(r.servers))
	for _, s := range r.servers {
		servers[s.id] = s
	}
	pending := map[string][]occurrence{}
	// Read the last occurrence in the same snapshot as the schedule. The
	// composite foreign key prevents scheduling a different team's resource.
	rows, err := tx.Query(ctx, `SELECT s.kind,s.id,s.team_id,s.server_id,s.frequency,s.resource_status,s.resource_type,c.last_tick
        FROM jobdispatch_schedules s
        LEFT JOIN jobdispatch_clock c ON c.team_id=s.team_id AND c.target_id=s.id AND c.kind=CASE s.kind
            WHEN 'tasks' THEN 'ScheduledTaskJob' WHEN 'backups' THEN 'DatabaseBackupJob'
            WHEN 'volume-backups' THEN 'VolumeBackupJob' END
        WHERE s.enabled AND ($1='' OR s.kind=$1)
          AND NOT EXISTS (SELECT 1 FROM jobdispatch_volume_executions v
              WHERE v.kind=s.kind AND v.backup_id=s.id AND v.stop_pending)
        ORDER BY s.id`, r.Type)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, frequency, status, resourceType string
		var id, team, serverID int64
		var last *time.Time
		if err := rows.Scan(&kind, &id, &team, &serverID, &frequency, &status, &resourceType, &last); err != nil {
			return err
		}
		s, exists := servers[serverID]
		if !exists || s.team != team {
			return errors.New("schedule server mismatch")
		}
		var previous time.Time
		if last != nil {
			previous = *last
		}
		at := due(frequency, location(s.Timezone), r.now, previous)
		if at.IsZero() {
			continue
		}
		entry := occurrence{target: target{team: team, id: id}, at: at}
		switch kind {
		case "tasks":
			entry.kind = "ScheduledTaskJob"
		case "backups":
			entry.kind = "DatabaseBackupJob"
		case "volume-backups":
			entry.kind = "VolumeBackupJob"
		}
		switch {
		case !s.functional():
			entry.skip = "server_not_functional"
		case !s.paid(r.Cloud):
			entry.skip = "subscription_unpaid"
		case kind == "tasks" && !strings.Contains(status, "running"):
			entry.skip = resourceType + "_not_running"
		}
		pending[kind] = append(pending[kind], entry)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// Interleave backups and tasks in ID order, as in the PHP manager.
	for i := 0; i < max(len(pending["backups"]), len(pending["tasks"])); i++ {
		for _, list := range [][]occurrence{pending["backups"], pending["tasks"]} {
			if i < len(list) {
				if err := list[i].capture(ctx, tx); err != nil {
					return err
				}
			}
		}
	}
	if r.Type == "" || r.Type == "volume-backups" {
		if err := r.recoverVolumes(ctx, tx, servers); err != nil {
			return err
		}
	}
	for _, entry := range pending["volume-backups"] {
		if err := entry.capture(ctx, tx); err != nil {
			return err
		}
	}
	if r.Type != "" && r.Type != "docker-cleanups" {
		return nil
	}
	for _, s := range r.servers {
		if s.Placeholder || !s.paid(r.Cloud) {
			continue
		}
		if s.Cleanup == "" {
			s.Cleanup = "hourly"
		}
		t := target{"DockerCleanupJob", s.team, s.id}
		last, err := t.last(ctx, tx)
		if err != nil {
			return err
		}
		at := due(s.Cleanup, location(s.Timezone), r.now, last)
		if at.IsZero() {
			continue
		}
		entry := occurrence{target: t, at: at, payload: map[string]bool{"delete_unused_volumes": s.DeleteVolumes, "delete_unused_networks": s.DeleteNetworks}}
		if !s.functional() {
			entry.skip = "server_not_functional"
		}
		if err := entry.capture(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}

func (entry occurrence) capture(ctx context.Context, tx pgx.Tx) error {
	claimed, err := entry.claim(ctx, tx, entry.at)
	if err != nil || !claimed {
		return err
	}
	return entry.record(ctx, tx, entry.at, entry.skip, entry.payload)
}

// A restart needs a functional server. S3-only recovery can still proceed
// when that server is offline. The PHP manager retries after five minutes
// and caps each tick at 100 attempts across all teams.
func (r run) recoverVolumes(ctx context.Context, tx pgx.Tx, servers map[int64]server) error {
	rows, err := tx.Query(ctx, `SELECT v.id,s.team_id,s.server_id,v.stop_pending
        FROM jobdispatch_volume_executions v
        JOIN jobdispatch_schedules s ON s.id=v.backup_id AND s.kind=v.kind
        LEFT JOIN jobdispatch_clock c ON c.kind='VolumeBackupRecoveryJob' AND c.team_id=s.team_id AND c.target_id=v.id
        WHERE (v.stop_pending OR v.s3_pending) AND NOT v.needs_attention
          AND (c.last_tick IS NULL OR c.last_tick<=$1)
        ORDER BY v.id`, r.now.Add(-5*time.Minute))
	if err != nil {
		return err
	}
	defer rows.Close()
	var batch []occurrence
	for len(batch) < 100 && rows.Next() {
		var id, team, serverID int64
		var restart bool
		if err := rows.Scan(&id, &team, &serverID, &restart); err != nil {
			return err
		}
		s, exists := servers[serverID]
		if !exists || s.team != team {
			return errors.New("volume recovery server mismatch")
		}
		if restart && !s.functional() {
			continue
		}
		batch = append(batch, occurrence{target: target{"VolumeBackupRecoveryJob", team, id}, at: r.now})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, entry := range batch {
		if err := entry.capture(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}
