package operator

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/jobs/backups"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

func init() {
	add(Command{Name: "worker:drain", Aliases: []string{"horizon:drain"}, Input: "{--dry-run : List the running work of this node and change nothing} {--timeout=120 : Seconds to wait until each stopped cron job has ended}",
		Help: "Pause the worker of this Cloud node and move its running deployments, scheduled tasks, and backups to the other node", Run: drainNode})
}

// pauseWait is longer than the time that the report of a crashed worker stays.
const pauseWait = 60 * time.Second

// moved is one deployment, task, or backup. Without a new ID, the problem tells why it was not moved.
type moved struct{ kind, resource, old, new, problem string }

// drainNode is HorizonNodeDrainer. The next worker of the queue takes the moved work.
func drainNode(c *Console) error {
	host := hostname()
	if !c.Instance.Cloud {
		return c.Fail("worker:drain runs only on Coolify Cloud.")
	}
	// killCommands would find no command to stop, and the runs would end only at the timeout.
	if !c.Flag("dry-run") && live.CanInspectWorker() != nil {
		return c.Fail("This user cannot stop the commands of the worker. Nothing was changed. Run worker:drain as the user of the worker: docker exec -u www-data coolify coolify worker:drain")
	}
	nodes, err := live.Nodes(c, c.Queue)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(nodes, func(n live.Node) bool { return n.Host != host && n.State == live.StateRunning }) {
		return c.Fail("No worker of another node is running, so no node can take the work.")
	}
	runs, err := backups.Running(c, c.Deps, host)
	if err != nil {
		return err
	}
	deployments, err := models.Pluck[models.ApplicationDeploymentQueue, int64](c, "id", "id", runningOn, host)
	if err != nil {
		return err
	}
	if c.Flag("dry-run") {
		var table [][]string
		for _, id := range deployments {
			row := []string{"deployment", "", ""}
			if err := c.DB.QueryRowContext(c, `SELECT COALESCE(application_name,''),deployment_uuid FROM application_deployment_queues WHERE id=$1`, id).Scan(&row[1], &row[2]); err != nil {
				return err
			}
			table = append(table, row)
		}
		for _, run := range runs {
			table = append(table, []string{run.Kind, run.Resource, run.UUID})
		}
		if len(table) == 0 {
			c.Line("No running work on this node.")
			return nil
		}
		c.Table([]string{"Kind", "Resource", "Running"}, table)
		return nil
	}
	if paused, err := c.pauseNode(host); err != nil {
		return err
	} else if !paused {
		return c.Fail("The worker of this node did not report paused. Nothing was moved. Run this command again, or run worker:continue.")
	}
	c.Line("The worker of this node is paused.")
	// A job can have started before the pause.
	if deployments, err = models.Pluck[models.ApplicationDeploymentQueue, int64](c, "id", "id", runningOn, host); err != nil {
		return err
	}
	if runs, err = backups.Running(c, c.Deps, host); err != nil {
		return err
	}
	var items []moved
	for _, id := range deployments {
		item, err := c.moveDeployment(id)
		if err != nil {
			item.problem = strings.TrimSpace(item.problem + " " + err.Error())
		}
		items = append(items, item)
	}
	stopped, err := c.moveRuns(host, runs, time.Duration(max(1, c.Number("timeout")))*time.Second)
	if err != nil {
		return err
	}
	items = append(items, stopped...)
	left := false
	var table [][]string
	for _, item := range items {
		left = left || item.new == ""
		if item.new == "" {
			item.new = "-"
		}
		table = append(table, []string{item.kind, item.resource, item.old, item.new, item.problem})
	}
	if len(items) == 0 {
		c.Line("No running work on this node.")
	} else {
		c.Table([]string{"Kind", "Resource", "Old", "New", "Problem"}, table)
	}
	c.Line("This node stays paused until you run worker:continue.")
	if left {
		return Failed
	}
	return nil
}

func (c *Console) pauseNode(host string) (bool, error) {
	if err := live.Pause(c, c.Queue, host); err != nil {
		return false, err
	}
	for deadline := time.Now().Add(pauseWait); ; {
		nodes, err := live.Nodes(c, c.Queue)
		if err != nil {
			return false, err
		}
		if !slices.ContainsFunc(nodes, func(n live.Node) bool { return n.Host == host && n.State != live.StatePaused }) {
			return true, nil
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		if err := c.wait(time.Second); err != nil {
			return false, err
		}
	}
}

func (c *Console) wait(d time.Duration) error {
	select {
	case <-c.Done():
		return c.Err()
	case <-time.After(d):
		return nil
	}
}

// moveDeployment cancels first, so the old and the new deployment never build at the same time. The copy goes through the
// normal admission, so it waits for the build limit of its server.
func (c *Console) moveDeployment(id int64) (item moved, err error) {
	item.kind = "deployment"
	err = c.Write.InTx(c, func(u *apiwrite.Unit) error {
		old, err := models.Load[models.ApplicationDeploymentQueue](u.Ctx, "id=$1", id)
		if err != nil || old == nil {
			return err
		}
		item.resource, item.old = phpvalue.OrEmpty(old.ApplicationName), old.DeploymentUUID
		app, err := deployqueue.Application(u, old, false)
		if err != nil {
			return err
		}
		if app == nil {
			item.problem = "The application no longer exists."
			return nil
		}
		server, err := u.Load("server", "id=$1", old.ServerID)
		if err != nil {
			return err
		}
		var destination *apiwrite.Record
		if server != nil {
			if destination, err = u.Load("standalone_docker", "id::text=$1 AND server_id=$2", old.DestinationID, server.ID()); err != nil {
				return err
			}
		}
		if cancelled, err := deployqueue.MarkCancelled(u, old); err != nil {
			return err
		} else if !cancelled {
			item.problem = "It ended before it was cancelled."
			return nil
		}
		if err := models.Refresh(u.Ctx, old); err != nil {
			return err
		}
		if err := deployqueue.LogOf(old).Add(u, deployqueue.Entry{Text: backups.MovedMessage, Kind: "stderr"}); err != nil {
			return err
		}
		if err := u.Commit(); err != nil {
			return err
		}
		var team int64
		err = u.Tx.QueryRowContext(u.Ctx, `SELECT p.team_id FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1`, app.Raw("environment_id")).Scan(&team)
		if err == nil {
			err = deployqueue.CleanUpCancelled(u, old, team)
		}
		if err != nil {
			item.problem = "The cleanup of the old deployment failed: " + err.Error()
			if err := u.Restart(); err != nil {
				return err
			}
		}
		request := copyOf(old, app, server, destination)
		if request.UUID, err = apiwrite.NewPublicID(); err != nil {
			return err
		}
		result, err := deployqueue.Queue(u, request)
		switch {
		case err != nil:
			item.problem += " The copy was not queued: " + err.Error()
			if err := u.Restart(); err != nil {
				return err
			}
		case result.Status == deployqueue.StatusSkipped:
			item.new, item.problem = result.UUID, item.problem+" A deployment of the same commit was already queued, so no copy was made."
		case result.Status != deployqueue.StatusQueued:
			item.problem += " The copy was not queued: " + result.Message
		default:
			item.new = result.UUID
			// As a webhook deployment, the copy would cancel newer deployments of webhooks. The job keeps a build server that it chose.
			if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE application_deployment_queues SET is_webhook=$2,build_server_id=COALESCE(build_server_id,$3),updated_at=$4 WHERE deployment_uuid=$1`,
				item.new, old.IsWebhook, old.BuildServerID, c.stamp()); err != nil {
				return err
			}
		}
		if err := deployqueue.AdvanceAfterCancel(u, app, old.ServerID); err != nil {
			return err
		}
		text := "The new deployment was not queued. Deploy the application again."
		if item.new != "" {
			text = "The work continues in deployment " + item.new + "."
		}
		return deployqueue.LogOf(old).Add(u, deployqueue.Entry{Text: text, Kind: "stderr"})
	})
	item.problem = strings.TrimSpace(item.problem)
	return item, err
}

func copyOf(old *models.ApplicationDeploymentQueue, app, server, destination *apiwrite.Record) deployqueue.Request {
	r := deployqueue.Request{Application: app, PullRequest: old.PullRequestID, Commit: old.Commit,
		Force: old.ForceRebuild, API: old.IsAPI, MCP: old.IsMCP, RestartOnly: old.RestartOnly, Rollback: old.Rollback, OnlyThisServer: old.OnlyThisServer,
		GitType: old.GitType, ImageTag: old.DockerRegistryImageTag, Server: server, Destination: destination, ParentUUID: old.ParentDeploymentUUID, BypassedBy: old.ScanGateBypassedBy}
	if r.BypassedBy != nil {
		if result, ok := old.ScanGateResult.Decode().(*apiwrite.Map); ok {
			r.PinnedImage, _ = result.Get("repo_digest").(string)
		}
	}
	return r
}

// moveRuns stops the runs and queues each one again after its job ended, so a run never works next to its copy.
func (c *Console) moveRuns(host string, runs []*backups.Run, timeout time.Duration) ([]moved, error) {
	var servers []*remote.Server
	for _, run := range runs {
		if err := run.MarkMoved(c, c.Deps, host, timeout+5*time.Minute); err != nil {
			return nil, err
		}
		if run.Server != nil {
			servers = append(servers, run.Server)
		}
	}
	if len(servers) > 0 {
		killCommands(servers)
	}
	for _, run := range runs {
		run.RemoveHelpers(c, c.Deps)
	}
	var items []moved
	for deadline := time.Now().Add(timeout); len(runs) > 0; {
		waiting := runs[:0:0]
		for _, run := range runs {
			ended, err := run.Ended(c, c.Deps)
			if err != nil {
				return items, err
			}
			if !ended {
				waiting = append(waiting, run)
				continue
			}
			item := moved{run.Kind, run.Resource, run.UUID, "queued again", ""}
			if item.problem, err = run.Restart(c, c.Deps); err != nil {
				return items, err
			}
			if item.problem != "" {
				item.new = ""
			}
			items = append(items, item)
		}
		if runs = waiting; len(runs) == 0 || time.Now().After(deadline) {
			break
		}
		if err := c.wait(time.Second); err != nil {
			return items, err
		}
	}
	for _, run := range runs {
		items = append(items, moved{run.Kind, run.Resource, run.UUID, "", fmt.Sprintf("Still running after %d s, so it was not queued again.", int(timeout.Seconds()))})
	}
	return items, nil
}

// killCommands kills the SSH commands that the scheduled tasks and backups of this node run on the servers. The worker marks
// them with the class of the job. A shared SSH master also has the mark, but it left the process tree of the worker. SIGKILL,
// because ssh ends with 255 on SIGTERM, which the worker takes for a lost connection and runs the commands again.
func killCommands(servers []*remote.Server) {
	marks := []string{}
	for _, class := range []string{"ScheduledTaskJob", "DatabaseBackupJob", "VolumeBackupJob"} {
		marks = append(marks, remote.JobMark(`App\Jobs\`+class), remote.JobMark(class))
	}
	parents := map[int]int{}
	files, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, file := range files {
		stat, err := os.ReadFile(file)
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(file)))
		if fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:])); err == nil && len(fields) > 1 {
			parents[pid], _ = strconv.Atoi(fields[1])
		}
	}
	words := func(pid int, name string) []string {
		raw, _ := os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, name))
		return strings.Split(string(raw), "\x00")
	}
	marked := func(pid int) bool {
		return slices.ContainsFunc(words(pid, "environ"), func(word string) bool { return slices.Contains(marks, word) })
	}
	for pid := range parents {
		target := func(word string) bool {
			return slices.ContainsFunc(servers, func(s *remote.Server) bool { return word == s.User+"@"+s.IP })
		}
		if !marked(pid) || !slices.ContainsFunc(words(pid, "cmdline"), target) {
			continue
		}
		// The first process without the mark above a command is the worker. The one above a shared master is init.
		above := parents[pid]
		for above > 1 && marked(above) {
			above = parents[above]
		}
		if above <= 1 || !slices.Contains(words(above, "cmdline"), "worker") {
			continue
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			log.Printf("operator: cannot stop process %d", pid)
		}
	}
}
