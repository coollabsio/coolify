package backups

import (
	"context"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodebackup"
	"app/internal/nodetask"
	wk "app/internal/workload"
	"app/models"

	"github.com/coollabsio/sentinel/protocol"
)

func (m *manager) instanceZone(ctx context.Context) *time.Location {
	var name string
	if err := m.DB.QueryRowContext(ctx, `SELECT COALESCE(instance_timezone, '') FROM instance_settings WHERE id=0`).Scan(&name); err == nil {
		if zone := apiwrite.Timezone(name); zone != nil {
			return zone
		}
	}
	return time.UTC
}

func (m *manager) teamPaid(ctx context.Context, team int64) (bool, error) {
	if !m.Instance.Cloud || team == 0 {
		return true, nil
	}
	var paid bool
	err := m.DB.QueryRowContext(ctx, `SELECT COALESCE((SELECT stripe_invoice_paid FROM subscriptions WHERE team_id=$1 ORDER BY id LIMIT 1), false)`, team).Scan(&paid)
	return paid, err
}

func (m *manager) nodeDatabaseSchedules(ctx context.Context, list []*scheduled) {
	for _, b := range list {
		m.each("backup", b, func(b *scheduled) error { return m.nodeDatabaseSchedule(ctx, b) })
	}
}

func (m *manager) nodeDatabaseSchedule(ctx context.Context, b *scheduled) error {
	if !b.found {
		if err := deleteRow[models.ScheduledDatabaseBackup](ctx, m.Deps, b.id); err != nil {
			return err
		}
		m.skip("backup", "database_deleted", b.id)
		return nil
	}
	read := m.Write.Context(ctx)
	workload, err := models.First[models.NodeWorkload](read, "", "id=$1", b.resource)
	if err != nil {
		return err
	}
	if workload == nil {
		if err := deleteRow[models.ScheduledDatabaseBackup](ctx, m.Deps, b.id); err != nil {
			return err
		}
		m.skip("backup", "database_deleted", b.id)
		return nil
	}
	node, err := nodebackup.FirstNode(read, workload.ID)
	if err != nil {
		return err
	}
	reason := ""
	switch engine := wk.Engine(workload); {
	case engine == nil || !engine.Dumps:
		reason = "dump_not_supported"
	case node == nil:
		reason = "database_not_deployed"
	case !node.IsReachable:
		reason = "node_offline"
	default:
		if nodebackup.EnsureCapabilities(node, nodebackup.DumpCapabilities) != nil {
			reason = "node_capability_missing"
		}
	}
	if reason == "" {
		paid, err := m.teamPaid(ctx, b.team)
		if err != nil {
			return err
		}
		if !paid {
			reason = "subscription_unpaid"
		}
	}
	target := &target{zone: m.instanceZone(ctx)}
	return m.start(ctx, occurrenceOf("scheduled-backup", "database-backup", b.frequency, b.id, target), reason)
}

func (m *manager) nodeTaskSchedules(ctx context.Context, list []*scheduled) {
	for _, t := range list {
		m.each("task", t, func(t *scheduled) error { return m.nodeTaskSchedule(ctx, t) })
	}
}

func (m *manager) nodeTaskSchedule(ctx context.Context, t *scheduled) error {
	read := m.Write.Context(ctx)
	workload, err := models.First[models.NodeWorkload](read, "", "id=$1", t.resource)
	if err != nil {
		return err
	}
	if workload == nil {
		return m.removeTask(ctx, t)
	}
	enabled, err := clusternode.Enabled(read)
	if err != nil {
		return err
	}
	node, _, err := nodetask.RunningContainer(read, workload)
	if err != nil {
		return err
	}
	reason := ""
	switch {
	case !enabled:
		reason = "nodes_disabled"
	case node == nil:
		reason = "application_not_running"
	case !node.IsReachable:
		reason = "node_offline"
	default:
		if supported, _ := clusternode.Supports(node, protocol.CapabilityWorkloadExec); !supported {
			reason = "node_capability_missing"
		}
	}
	if reason == "" {
		paid, err := m.teamPaid(ctx, t.team)
		if err != nil {
			return err
		}
		if !paid {
			reason = "subscription_unpaid"
		}
	}
	return m.start(ctx, occurrenceOf("scheduled-task", "scheduled-task", t.frequency, t.id, &target{zone: m.instanceZone(ctx)}), reason)
}

func (m *manager) nodeVolumeSchedule(ctx context.Context, b *scheduled) error {
	if !b.found {
		if err := deleteRow[models.ScheduledVolumeBackup](ctx, m.Deps, b.id); err != nil {
			return err
		}
		m.skip("volume backup", "resource_deleted", b.id)
		return nil
	}
	read := m.Write.Context(ctx)
	volume, err := models.First[models.NodeVolume](read, "", "id=$1", b.resource)
	if err != nil {
		return err
	}
	if volume == nil {
		if err := deleteRow[models.ScheduledVolumeBackup](ctx, m.Deps, b.id); err != nil {
			return err
		}
		m.skip("volume backup", "resource_deleted", b.id)
		return nil
	}
	node, err := nodebackup.VolumeNode(read, volume)
	if err != nil {
		return err
	}
	reason := ""
	switch {
	case node == nil:
		reason = "volume_not_created"
	case !node.IsReachable:
		reason = "node_offline"
	case nodebackup.EnsureCapabilities(node, nodebackup.VolumeCapabilities) != nil:
		reason = "node_capability_missing"
	}
	if reason == "" {
		paid, err := m.teamPaid(ctx, b.team)
		if err != nil {
			return err
		}
		if !paid {
			reason = "subscription_unpaid"
		}
	}
	target := &target{zone: m.instanceZone(ctx)}
	return m.start(ctx, occurrenceOf("scheduled-volume-backup", "volume-backup", b.frequency, b.id, target), reason)
}
