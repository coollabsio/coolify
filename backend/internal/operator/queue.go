package operator

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/horizon"
	"app/internal/live"
	"app/models"
)

func init() {
	add(Command{Name: "worker:terminate", Aliases: []string{"horizon:terminate", "queue:restart"}, Input: "{--wait : Not used}", Offline: true,
		Help: "Let the worker finish its running jobs without a time limit and restart", Run: func(*Console) error { return live.Terminate() }})
	add(Command{Name: "worker:pause", Aliases: []string{"horizon:pause"}, Help: "Pause the worker of this node", Run: func(c *Console) error {
		if err := live.Pause(c, c.Queue, hostname()); err != nil {
			return err
		}
		c.Line("The worker of this node finishes its jobs and takes no new one.")
		return nil
	}})
	add(Command{Name: "worker:continue", Aliases: []string{"horizon:continue"}, Help: "Continue the worker of this node", Run: func(c *Console) error {
		if err := live.Continue(c, c.Queue, hostname()); err != nil {
			return err
		}
		c.Line("The worker of this node continues in a few seconds.")
		return nil
	}})
	add(Command{Name: "worker:status", Aliases: []string{"horizon:status"}, Help: "Get the current status of the workers", Run: workerStatus})
	add(Command{Name: "worker:list", Aliases: []string{"horizon:list", "horizon:manage", "horizon:supervisors"},
		Input: "{--can-i-restart-this-worker : Exit with 1 while this node runs a deployment} {--job-status= : Print the status of the job with this id}",
		Help:  "List the workers, their queues, and their running jobs", Run: manageWorkers})
	add(Command{Name: "deployments:running", Input: "{--all : Also list the deployments}", Help: "Exit with 1 while this node runs a deployment, a scheduled task, or a backup", Run: runningWork})
	add(Command{Name: "queue:failed", Help: "List all of the failed queue jobs", Run: failedJobs})
	add(Command{Name: "queue:retry", Input: `{id : The id of the failed job, or "all"}`, Help: "Retry a failed queue job", Run: retryJobs})
	add(Command{Name: "queue:forget", Input: "{id : The id of the failed job}", Help: "Delete a failed queue job", Run: func(c *Console) error {
		result, err := c.DB.ExecContext(c, `DELETE FROM failed_jobs WHERE uuid=$1`, c.Text("id"))
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return c.Fail("No failed job matches the given ID.")
		}
		c.Line("Failed job deleted successfully.")
		return nil
	}})
	add(Command{Name: "queue:flush", Help: "Flush all of the failed queue jobs", Run: func(c *Console) error {
		if _, err := c.DB.ExecContext(c, `DELETE FROM failed_jobs`); err != nil {
			return err
		}
		c.Line("All failed jobs deleted successfully.")
		return nil
	}})
}

// Seconds that a run may take longer than its own timeout, and the timeout of a volume backup without one.
const (
	taskMargin    = 120
	backupMargin  = 120
	volumeTimeout = 36000
)

func hostname() string {
	name, _ := os.Hostname()
	return name
}

// workerStatus exits with 0 while a worker runs, with 1 when all are paused, and with 2 without a worker, as Horizon does.
func workerStatus(c *Console) error {
	nodes, err := live.Nodes(c, c.Queue)
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		c.Line("The worker is inactive.")
		return Exit(2)
	}
	for _, node := range nodes {
		if node.State == live.StateRunning {
			c.Line("The worker is running.")
			return nil
		}
	}
	return c.Fail("The worker is paused.")
}

// runningOn is the condition for the deployments that a host runs.
const runningOn = "horizon_job_worker=$1 AND status='in_progress'"

func manageWorkers(c *Console) error {
	if c.Flag("can-i-restart-this-worker") {
		busy, err := models.Exists[models.ApplicationDeploymentQueue](c, runningOn, hostname())
		if err != nil {
			return err
		}
		if busy {
			return Failed
		}
		return nil
	}
	status, err := live.Status(c, c.Queue)
	if err != nil {
		return err
	}
	if id := c.Text("job-status"); id != "" {
		state := "unknown"
		for _, node := range status.Nodes {
			for _, job := range node.Jobs {
				if job.ID == id {
					state = "reserved"
				}
			}
		}
		c.Line(state)
		return nil
	}
	if len(status.Nodes) == 0 {
		c.Line("No workers are running.")
	}
	var pools, jobs, queues [][]string
	for _, node := range status.Nodes {
		for _, pool := range node.Pools {
			pools = append(pools, []string{node.Host, node.State, pool.Name, strings.Join(pool.Queues, ", "), fmt.Sprintf("%d of %d", pool.Busy, pool.Slots)})
		}
		for _, job := range node.Jobs {
			jobs = append(jobs, []string{node.Host, job.ID, job.Class, job.Queue, time.Unix(job.StartedAt, 0).UTC().Format(time.DateTime)})
		}
	}
	for _, queue := range status.Queues {
		queues = append(queues, []string{queue.Name, strconv.FormatInt(queue.Waiting, 10), strconv.FormatInt(queue.Delayed, 10), strconv.FormatInt(queue.Running, 10)})
	}
	c.Table([]string{"Node", "Status", "Pool", "Queues", "Busy"}, pools)
	c.Table([]string{"Queue", "Waiting", "Delayed", "Running"}, queues)
	c.Table([]string{"Node", "Job", "Class", "Queue", "Started (UTC)"}, jobs)
	return nil
}

// runningWork is isAnyDeploymentInprogress(), which an upgrade on Coolify Cloud waits for.
func runningWork(c *Console) error {
	rows, err := c.DB.QueryContext(c, `SELECT COALESCE(application_name,'Unknown'),COALESCE(server_name,'Unknown'),to_char(created_at,'YYYY-MM-DD HH24:MI:SS'),deployment_uuid
 FROM application_deployment_queues WHERE horizon_job_worker=$1 AND status='in_progress' ORDER BY id`, hostname())
	if err != nil {
		return err
	}
	defer rows.Close()
	var deployments [][]string
	for rows.Next() {
		row := make([]string, 4)
		if err := rows.Scan(&row[0], &row[1], &row[2], &row[3]); err != nil {
			return err
		}
		deployments = append(deployments, row)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// A run that is older than the timeout of its job is stale.
	var scheduled int
	if err := c.DB.QueryRowContext(c, `SELECT
 (SELECT COUNT(*) FROM scheduled_task_executions e LEFT JOIN scheduled_tasks s ON s.id=e.scheduled_task_id WHERE e.worker_host=$1 AND e.status='running' AND e.created_at > $2::timestamp - make_interval(secs => COALESCE(s.timeout,300)+$3))
+(SELECT COUNT(*) FROM scheduled_database_backup_executions e LEFT JOIN scheduled_database_backups s ON s.id=e.scheduled_database_backup_id WHERE e.worker_host=$1 AND e.status='running' AND e.created_at > $2::timestamp - make_interval(secs => COALESCE(s.timeout,3600)+$4))
+(SELECT COUNT(*) FROM scheduled_volume_backup_executions e LEFT JOIN scheduled_volume_backups s ON s.id=e.scheduled_volume_backup_id WHERE e.worker_host=$1 AND e.status='running' AND e.created_at > $2::timestamp - make_interval(secs => COALESCE(s.timeout,$5)))`,
		hostname(), c.stamp(), taskMargin, backupMargin, volumeTimeout).Scan(&scheduled); err != nil {
		return err
	}
	if len(deployments) == 0 && scheduled == 0 {
		c.Line("No active deployments or scheduled jobs in progress.")
		return nil
	}
	c.Line("\n=== Running Deployments ===")
	c.Line("Total active deployments: %d", len(deployments))
	c.Line("Total running scheduled jobs: %d", scheduled)
	if c.Flag("all") {
		c.Table([]string{"Application", "Server", "Started", "Deployment"}, deployments)
	}
	return Failed
}

func failedJobs(c *Console) error {
	jobs, err := horizon.FailedJobs(c, c.DB, 0)
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		c.Line("No failed jobs found.")
		return nil
	}
	var out [][]string
	for _, job := range jobs {
		out = append(out, []string{time.Unix(job.FailedAt, 0).UTC().Format(time.DateTime), job.UUID, job.Class, job.Error})
	}
	c.Table([]string{"Failed at", "ID", "Job", "Error"}, out)
	return nil
}

// retryJobs queues failed jobs again, also the ones that failed in PHP.
func retryJobs(c *Console) error {
	ids := []string{c.Text("id")}
	if c.Text("id") == "all" {
		jobs, err := horizon.FailedJobs(c, c.DB, 0)
		if err != nil {
			return err
		}
		ids = nil
		for _, job := range slices.Backward(jobs) {
			ids = append(ids, job.UUID)
		}
	}
	if len(ids) == 0 {
		return c.Fail("No retryable jobs found.")
	}
	failed := false
	for _, id := range ids {
		switch err := c.retry(id); {
		case errors.Is(err, horizon.ErrNotFailed):
			return c.Fail("No retryable jobs found.")
		case err != nil:
			c.Line("%s cannot run again: %v", id, err)
			failed = true
		default:
			c.Line("%s is in the queue again.", id)
		}
	}
	if failed {
		return Failed
	}
	return nil
}

func (c *Console) retry(id string) error {
	tx, err := c.DB.BeginTx(c, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := horizon.Retry(c, tx, c.DB, c.Queue, id); err != nil {
		return err
	}
	return tx.Commit()
}
