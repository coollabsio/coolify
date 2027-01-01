package backups

import (
	"context"
	"strings"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/schedule"
	"app/models"
)

// Schedule is an enabled schedule for the commands of an operator.
type Schedule struct {
	ID        int64
	Name      string // Empty for a backup, which has no name.
	Kind      string // The class of the database.
	Frequency string
	Server    string // The name. Empty when the server is gone.
	Zone      *time.Location
	resource  *scheduled
	isTask    bool
}

// List returns the enabled "backups" or "tasks".
func List(ctx context.Context, d *live.Deps, kind string) ([]*Schedule, error) {
	m := &manager{Deliveries: schedule.Deliveries{Deps: d}, now: d.Now(), servers: map[int64]*target{}}
	query := backupsSQL
	if kind == "tasks" {
		query = tasksSQL
	}
	var out []*Schedule
	var last *int64
	for {
		found, err := m.chunk(ctx, last, query)
		if err != nil || len(found) == 0 {
			return out, err
		}
		last = &found[len(found)-1].id
		for _, s := range found {
			if s.target, err = m.server(ctx, s.server); err != nil {
				return nil, err
			}
			one := &Schedule{ID: s.id, Kind: s.kind, Frequency: s.frequency, Zone: time.UTC, resource: s, isTask: kind == "tasks"}
			if s.target != nil {
				one.Zone = s.target.zone
				if one.Server, err = models.Value[models.Server, string](models.WithTrashed(d.Write.Context(ctx)), "name", "id=$1", *s.server); err != nil {
					return nil, err
				}
			}
			if one.isTask {
				if one.Name, err = models.Value[models.ScheduledTask, string](d.Write.Context(ctx), "name", "id=$1", s.id); err != nil {
					return nil, err
				}
			}
			out = append(out, one)
		}
	}
}

// Missing tells which part of the schedule is gone, or "".
func (s *Schedule) Missing() string {
	switch {
	case !s.isTask && !s.resource.found:
		return "missing database"
	case s.resource.target == nil:
		return "missing server"
	}
	return ""
}

// Remove deletes a schedule with a missing part. The schedule of a database that Coolify deletes now stays, because the
// deletion finds the backup files with it.
func (s *Schedule) Remove(ctx context.Context, d *live.Deps) error {
	m := &manager{Deliveries: schedule.Deliveries{Deps: d}, now: d.Now(), servers: map[int64]*target{}}
	if s.isTask {
		return m.removeTask(ctx, s.resource)
	}
	return m.removeBackup(ctx, s.resource)
}

// Blocked tells why the schedule cannot run now, or "".
func (s *Schedule) Blocked(ctx context.Context, d *live.Deps) (string, error) {
	r := s.resource
	switch {
	case !r.target.functional:
		return "server not functional", nil
	case r.target.unpaid:
		return "subscription not paid", nil
	case r.appStatus != nil && !strings.Contains(*r.appStatus, "running"):
		return "application not running", nil
	case r.service != nil:
		m := &manager{Deliveries: schedule.Deliveries{Deps: d}}
		status, err := m.serviceStatus(ctx, *r.service)
		if err != nil || strings.Contains(status, "running") {
			return "", err
		}
		return "service not running", nil
	}
	return "", nil
}

// Start queues the job, also when the schedule is not due.
func (s *Schedule) Start(ctx context.Context, d *live.Deps) error {
	job := handoff.Job{Class: `App\Jobs\DatabaseBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledDatabaseBackup", s.ID)}}
	if s.isTask {
		job = handoff.Job{Class: `App\Jobs\ScheduledTaskJob`, Args: handoff.Args{"task": handoff.Model("ScheduledTask", s.ID)}}
	}
	return d.Queue.Push(ctx, job)
}
