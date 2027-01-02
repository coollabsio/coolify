package operator

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/jobs/backups"
	"app/internal/phptime"
	"app/internal/schedule"
	"app/internal/scheduler"
	"app/internal/sqltext"
	"app/models"
)

func init() {
	add(Command{Name: "scheduled:dispatch", Input: "{--type= : Only one schedule type: backups, tasks, volume-backups, or docker-cleanups. Empty runs all types.}",
		Help: "Dispatch the due scheduled backups, tasks, volume backups, and Docker cleanups", Run: dispatchSchedules})
	add(Command{Name: "scheduled:diagnostics", Input: "{--type=all : Type to inspect: docker-cleanup, backups, tasks, server-jobs, deliveries, all} {--server= : Filter by server ID}",
		Help: "Inspect scheduled job state, due schedules, and open deliveries without changing anything", Run: diagnoseSchedules})
	add(Command{Name: "schedule:run-manual", Input: `{--type=all : Type of jobs to run (all, backups, tasks)} {--frequency= : Filter by frequency (daily, hourly, weekly, monthly, yearly, or cron expression)}
 {--chunk=5 : Number of jobs to process in each batch} {--delay=30 : Delay in seconds between batches} {--max= : Maximum number of jobs to process (useful for testing)}
 {--dry-run : Show what would be executed without actually running jobs}`, Help: "Manually run scheduled database backups and tasks when cron fails", Run: runSchedules})
	add(Command{Name: "schedule:run", Help: "Run the scheduled commands that are due now", Run: func(c *Console) error {
		(&scheduler.Scheduler{Deps: c.Deps}).Tick(c)
		return c.Err()
	}})
}

func dispatchSchedules(c *Console) error {
	kind := c.Text("type")
	if kind != "" && kind != "0" && !slices.Contains(backups.ScheduleTypes, kind) {
		c.Line("Unknown type [%s]. Use one of: %s.", kind, strings.Join(backups.ScheduleTypes, ", "))
		return Exit(2)
	}
	return backups.Dispatch(c, c.Deps, strings.TrimPrefix(kind, "0"))
}

func runSchedules(c *Console) error {
	kind, frequency, limit, dryRun := c.Text("type"), c.Text("frequency"), c.Number("max"), c.Flag("dry-run")
	note := func(on bool, text string) string {
		if on {
			return text
		}
		return ""
	}
	size := c.Number("chunk")
	if size < 1 {
		return c.Fail("--chunk must be at least 1.")
	}
	c.Line("Starting manual execution of scheduled jobs...%s", note(dryRun, " (DRY RUN)"))
	c.Line("Type: %s%s, Chunk size: %d, Delay: %ds%s%s", kind, note(frequency != "", ", Frequency: "+frequency), size, c.Number("delay"),
		note(limit > 0, ", Max jobs: "+strconv.Itoa(limit)), note(dryRun, ", Dry run: enabled"))
	if dryRun {
		c.Line("DRY RUN MODE: No jobs will actually be dispatched")
	}
	for _, group := range []struct{ kind, one, many, heading string }{{"backups", "backup", "scheduled backups", "scheduled database backups"}, {"tasks", "task", "scheduled tasks", "scheduled tasks"}} {
		if kind != "all" && kind != group.kind {
			continue
		}
		c.Line("Processing %s...", group.heading)
		with := note(frequency != "", " with frequency '"+frequency+"'")
		list, err := backups.List(c, c.Deps, group.kind)
		if err != nil {
			return err
		}
		if frequency != "" {
			list = slices.DeleteFunc(list, func(s *backups.Schedule) bool { return s.Frequency != frequency })
		}
		if len(list) == 0 {
			c.Line("No enabled %s found%s.", group.many, with)
			continue
		}
		var ready []*backups.Schedule
		for _, s := range list {
			if missing := s.Missing(); missing != "" {
				c.Line("Deleting %s %d - %s", group.one, s.ID, missing)
				if !dryRun { // PHP deletes it also in a dry run.
					if err := s.Remove(c, c.Deps); err != nil {
						return err
					}
				}
				continue
			}
			blocked, err := s.Blocked(c, c.Deps)
			if err != nil {
				return err
			}
			if blocked != "" {
				c.Line("Skipping %s %d - %s", group.one, s.ID, blocked)
				continue
			}
			ready = append(ready, s)
		}
		if limit > 0 && len(ready) > limit {
			ready = ready[:limit]
			c.Line("Limited to %d %s for testing", limit, group.many)
		}
		c.Line("Found %d valid %s to process%s", len(ready), group.many, with)
		batches := slices.Collect(slices.Chunk(ready, size))
		for i, batch := range batches {
			c.Line("Processing %s batch %d of %d (%d items)", group.one, i+1, len(batches), len(batch))
			for _, s := range batch {
				label := fmt.Sprintf("%s job for: %s (ID: %d, Frequency: %s)", group.one, s.Name, s.ID, s.Frequency)
				if dryRun {
					c.Line("🔍 Would dispatch %s", label)
				} else if err := s.Start(c, c.Deps); err != nil {
					c.Line("✗ Failed to dispatch %s: %v", label, err)
				} else {
					c.Line("✓ Dispatched %s", label)
				}
			}
			if i < len(batches)-1 && !dryRun {
				c.Line("Waiting %d seconds before next batch...", c.Number("delay"))
				select {
				case <-c.Done():
					return c.Err()
				case <-time.After(time.Duration(c.Number("delay")) * time.Second):
				}
			}
		}
	}
	c.Line("Completed manual execution of scheduled jobs.%s", note(dryRun, " (DRY RUN)"))
	return nil
}

// dueNow is shouldRunCronNow() without a key. An invalid frequency stops the command in PHP.
func (c *Console) dueNow(frequency string, zone *time.Location) string {
	cron, err := schedule.Parse(frequency)
	switch {
	case err != nil:
		return "invalid"
	case cron.Due(c.Now().In(zone)):
		return "YES"
	}
	return "no"
}

var presets = map[string]string{"every_minute": "* * * * *", "hourly": "0 * * * *", "daily": "0 0 * * *", "weekly": "0 0 * * 0", "monthly": "0 0 1 * *", "yearly": "0 0 1 1 *",
	"@hourly": "0 * * * *", "@daily": "0 0 * * *", "@weekly": "0 0 * * 0", "@monthly": "0 0 1 * *", "@yearly": "0 0 1 1 *"}

func expanded(frequency string) string { return cmp.Or(presets[frequency], frequency) }

func (c *Console) lastScheduled(key string) (string, error) {
	at, err := models.Value[models.ScheduledJobState, *time.Time](c, "last_scheduled_for", "schedule_key=$1", key)
	if errors.Is(err, sql.ErrNoRows) {
		return "never", nil
	}
	if err != nil || at == nil {
		return "never", err
	}
	return phptime.ISO(*at), nil
}

func diagnoseSchedules(c *Console) error {
	beat, found, err := c.Cache().Get(c, "scheduled-job-manager:heartbeat")
	if err != nil {
		return err
	}
	if at, wrong := time.Parse(time.RFC3339, beat); found && wrong == nil {
		c.Line("Scheduler heartbeat: %s (%s ago)", beat, c.Now().Sub(at).Round(time.Second))
	} else {
		c.Line("Scheduler heartbeat: MISSING — ScheduledJobManager may not be running")
	}
	c.Line("")
	kind := c.Text("type")
	for _, part := range []struct {
		kind string
		run  func(*Console) error
	}{{"docker-cleanup", diagnoseServers}, {"backups", func(c *Console) error { return diagnoseResources(c, "backups") }}, {"tasks", func(c *Console) error { return diagnoseResources(c, "tasks") }},
		{"server-jobs", diagnoseServerJobs}, {"deliveries", diagnoseDeliveries}} {
		if kind != "all" && kind != part.kind {
			continue
		}
		if err := part.run(c); err != nil {
			return err
		}
		c.Line("")
	}
	return nil
}

type diagnosed struct {
	id                              int64
	name, zoneName                  string
	zone                            *time.Location
	cleanup, patch, storage, latest string
}

// diagnosedServers are the servers that the manager checks: on Coolify Cloud those of paying teams and its own.
func (c *Console) diagnosedServers() ([]diagnosed, error) {
	where, args := sqltext.SQL(`s.deleted_at IS NULL AND s.ip<>'1.2.3.4'`), []any(nil)
	if filter := c.Text("server"); filter != "" {
		where, args = where+` AND s.id=$1`, []any{c.Number("server")}
	}
	if c.Instance.Cloud {
		where += ` AND (s.team_id=0 OR EXISTS(SELECT 1 FROM subscriptions x WHERE x.team_id=s.team_id AND x.stripe_invoice_paid))`
	}
	rows, err := c.DB.QueryContext(c, `SELECT s.id,s.name,COALESCE(t.server_timezone,''),COALESCE(t.docker_cleanup_frequency,'0 * * * *'),COALESCE(t.patch_check_frequency,''),
 COALESCE(t.server_disk_usage_check_frequency,'0 23 * * *'),COALESCE((SELECT e.status||' @ '||to_char(e.created_at,'YYYY-MM-DD HH24:MI:SS') FROM docker_cleanup_executions e WHERE e.server_id=s.id ORDER BY e.created_at DESC LIMIT 1),'never')
 FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id WHERE `+where+` ORDER BY s.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []diagnosed
	for rows.Next() {
		var s diagnosed
		if err := rows.Scan(&s.id, &s.name, &s.zoneName, &s.cleanup, &s.patch, &s.storage, &s.latest); err != nil {
			return nil, err
		}
		if s.zone = apiwrite.Timezone(s.zoneName); s.zone == nil {
			s.zone, s.zoneName = time.UTC, "UTC"
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func diagnoseServers(c *Console) error {
	c.Line("=== Docker Cleanup Jobs ===")
	servers, err := c.diagnosedServers()
	if err != nil {
		return err
	}
	var rows [][]string
	for _, s := range servers {
		key, frequency := "docker-cleanup:"+strconv.FormatInt(s.id, 10), expanded(s.cleanup)
		last, err := c.lastScheduled(key)
		if err != nil {
			return err
		}
		rows = append(rows, []string{strconv.FormatInt(s.id, 10), s.name, s.zoneName, frequency, key, last, c.dueNow(frequency, s.zone), s.latest})
	}
	c.Table([]string{"ID", "Server", "TZ", "Frequency", "Schedule Key", "Last Scheduled For", "Due Now", "Last Execution"}, rows)
	return nil
}

func diagnoseResources(c *Console, kind string) error {
	heading, titles, prefix := "=== Scheduled Backups ===", []string{"Backup ID", "DB Type"}, "scheduled-backup:"
	if kind == "tasks" {
		heading, titles, prefix = "=== Scheduled Tasks ===", []string{"Task ID", "Name"}, "scheduled-task:"
	}
	c.Line(heading)
	list, err := backups.List(c, c.Deps, kind)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, s := range list {
		id := strconv.FormatInt(s.ID, 10)
		last, err := c.lastScheduled(prefix + id)
		if err != nil {
			return err
		}
		frequency := expanded(s.Frequency)
		rows = append(rows, []string{id, cmp.Or(s.Name, s.Kind, "unknown"), cmp.Or(s.Server, "N/A"), frequency, last, c.dueNow(frequency, s.Zone)})
	}
	c.Table(append(titles, "Server", "Frequency", "Last Scheduled For", "Due Now"), rows)
	return nil
}

func diagnoseServerJobs(c *Console) error {
	c.Line("=== Server Manager Jobs ===")
	servers, err := c.diagnosedServers()
	if err != nil {
		return err
	}
	check := "* * * * *"
	if c.Instance.Cloud {
		check = "*/5 * * * *"
	}
	var rows [][]string
	for _, s := range servers {
		id := strconv.FormatInt(s.id, 10)
		slot := s.id % (20 * 60)
		for _, job := range [][2]string{{"server-patch-check-v2:", cmp.Or(s.patch, fmt.Sprintf("%d %d * * 0", slot%60, 4+slot/60))}, {"sentinel-version-check-v2:", fmt.Sprintf("%d * * * *", s.id%60)},
			{"server-check:", check}, {"server-storage-check:", s.storage}} {
			value, found, err := c.Cache().Get(c, job[0]+id)
			if err != nil {
				return err
			}
			if !found {
				value = "<missing>"
			}
			frequency := expanded(job[1])
			rows = append(rows, []string{id, s.name, job[0] + id, frequency, value, c.dueNow(frequency, s.zone)})
		}
	}
	c.Table([]string{"Server ID", "Server", "Dedup Key", "Frequency", "Cache Value", "Due Now"}, rows)
	return nil
}

func diagnoseDeliveries(c *Console) error {
	c.Line("=== Open and failed deliveries (failed ones are kept for 30 days) ===")
	list, err := c.DB.QueryContext(c, `SELECT job_type,status,COUNT(*)::text,to_char(MIN(scheduled_for),'YYYY-MM-DD HH24:MI:SS') FROM scheduled_job_deliveries WHERE status IN ('pending','enqueued','claimed','failed') GROUP BY job_type,status ORDER BY job_type,status`)
	if err != nil {
		return err
	}
	defer list.Close()
	var rows [][]string
	for list.Next() {
		row := make([]string, 4)
		if err := list.Scan(&row[0], &row[1], &row[2], &row[3]); err != nil {
			return err
		}
		rows = append(rows, row)
	}
	c.Table([]string{"Job Type", "Status", "Count", "Oldest Due (UTC)"}, rows)
	return list.Err()
}
