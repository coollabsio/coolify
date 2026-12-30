package misc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/imagescan"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/remote"
	"app/internal/schedule"
	"app/internal/stopping"
	"app/models"
)

const (
	cleanupTimeout  = 600 * time.Second
	cleanupLock     = cleanupTimeout + time.Minute // Longer than the timeout, so that two cleanups never run on one server.
	cleanupDeadline = 540 * time.Second
	manualRelease   = time.Minute
)

func init() {
	live.Register("DockerCleanupJob", dockerCleanupJob, live.Options{
		Timeout: cleanupTimeout, RetryUntil: cleanupLock + 2*manualRelease, MaxExceptions: 1, Failed: dockerCleanupFailed,
		Overlap: &live.Overlap{Key: cleanupLockKey, Shared: true, ExpireAfter: cleanupLock, Dropped: cleanupDropped},
	})
	live.RegisterAction(`Server\CleanupDocker`, cleanupDockerAction, live.Options{
		Timeout: cleanupTimeout,
		Wait:    time.Minute, // Stops of many resources in this time become one cleanup.
		Unique:  &live.Unique{ID: cleanupServerUUID, For: 300 * time.Second, UntilProcessing: true},
		Overlap: &live.Overlap{Key: cleanupLockKey, Shared: true, ExpireAfter: cleanupLock},
	})
}

type cleanupArgs struct {
	Server handoff.ModelRef

	DeleteUnusedVolumes  bool
	DeleteUnusedNetworks bool

	// DockerCleanupJob
	ManualCleanup  bool
	OccurrenceUUID *string `json:"occurrenceUuid"`

	// CleanupDocker
	OnlyAboveThreshold              bool
	PruneBuildCacheDuringDeployment bool
}

func readCleanupArgs(raw json.RawMessage) (a cleanupArgs, err error) {
	return a, json.Unmarshal(raw, &a)
}

func cleanupServerUUID(ctx context.Context, d *live.Deps, raw json.RawMessage) (uuid string, err error) {
	a, err := readCleanupArgs(raw)
	if err != nil {
		return "", err
	}
	uuid, err = models.Value[models.Server, string](models.WithTrashed(d.Write.Context(ctx)), "uuid", "id=$1", a.Server.ID)
	if errors.Is(err, sql.ErrNoRows) {
		err = live.ErrMissingModel
	}
	return uuid, err
}

func cleanupLockKey(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
	uuid, err := cleanupServerUUID(ctx, d, raw)
	return "docker-cleanup-" + uuid, err
}

// cleanupDropped runs when another cleanup has the server. Only a manual run waits for it.
func cleanupDropped(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	a, err := readCleanupArgs(raw)
	if err != nil {
		return err
	}
	if a.OccurrenceUUID != nil {
		if err := (schedule.Deliveries{Deps: d}).Skip(ctx, *a.OccurrenceUUID); err != nil {
			return err
		}
	}
	if a.ManualCleanup {
		return live.Release(manualRelease)
	}
	return nil
}

func executionKey(ctx context.Context) string { return "docker-cleanup-execution:" + live.ID(ctx) }

func dockerCleanupJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	a, err := readCleanupArgs(raw)
	if err != nil {
		return err
	}
	server, err := stopping.LoadServer(ctx, d.DB, a.Server.ID, true)
	if err != nil {
		return err
	}
	if server == nil {
		return live.ErrMissingModel
	}
	deliveries := schedule.Deliveries{Deps: d}
	if apiwrite.Bool(a.OccurrenceUUID) {
		if claimed, err := deliveries.Claim(ctx, *a.OccurrenceUUID, live.ID(ctx)); err != nil || !claimed {
			return err
		}
	}
	env := d.ServerEnv()
	var execution int64
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		created, err := models.Create[models.DockerCleanupExecution](u.Ctx, apiwrite.M("server_id", server.ID))
		if err == nil {
			execution = created.ID
		}
		return err
	})
	if err != nil {
		return err
	}
	if err := env.Cache.Put(ctx, executionKey(ctx), itoa(execution), workerRetryAfter()+time.Hour); err != nil {
		return err
	}
	changed := func() {
		if env.Push(ctx, `App\Events\DockerCleanupDone`, handoff.Args{"execution": handoff.Model("DockerCleanupExecution", execution)}) != nil {
			warn("cannot announce Docker cleanup %d", execution)
		}
	}
	changed()

	run := cleanupRun{Deps: d, server: server, deadline: d.Now().Add(cleanupDeadline)}
	status, message, log, err := run.job(ctx, a)
	if err != nil {
		if ctx.Err() != nil {
			return err // The Failed hook ends the execution of a run that timed out.
		}
		text := remote.Redact(err.Error(), nil, nil)
		if saveErr := finishCleanup(ctx, d, execution, "failed", text, nil); saveErr != nil {
			return errors.Join(err, saveErr)
		}
		changed()
		if notifyErr := cleanupFailure(ctx, d, server, text); notifyErr != nil {
			return errors.Join(err, notifyErr)
		}
		return err
	}
	if err := finishCleanup(ctx, d, execution, status, message, log); err != nil {
		return err
	}
	if status == "success" {
		if err := cleanupSuccess(ctx, d, server, message); err != nil {
			return err
		}
	}
	changed()
	if apiwrite.Bool(a.OccurrenceUUID) {
		if err := deliveries.Complete(ctx, *a.OccurrenceUUID, live.ID(ctx)); err != nil {
			return err
		}
	}
	return env.Cache.Forget(ctx, executionKey(ctx))
}

// workerRetryAfter is retry_after of the redis queue connection.
func workerRetryAfter() time.Duration { return 86400 * time.Second }

func finishCleanup(ctx context.Context, d *live.Deps, id int64, status, message string, log []any) error {
	var text any
	if log != nil {
		encoded, err := apiwrite.Encode(log)
		if err != nil {
			return err
		}
		text = string(encoded)
	}
	_, err := d.DB.ExecContext(ctx, `UPDATE docker_cleanup_executions SET status=$2, message=$3, cleanup_log=coalesce($4::json, cleanup_log), finished_at=$5::timestamp, updated_at=$5::timestamp WHERE id=$1`,
		id, status, message, text, stamp(d))
	return err
}

func cleanupFailure(ctx context.Context, d *live.Deps, s *stopping.Server, text string) error {
	return d.ServerEnv().Notify(ctx, s.TeamID, `Server\DockerCleanupFailed`, handoff.Args{
		"server": handoff.Model("Server", s.ID), "message": "Docker cleanup job failed with the following error: " + text})
}

// cleanupSuccess also tells the team once that a cleanup that failed before works again.
func cleanupSuccess(ctx context.Context, d *live.Deps, s *stopping.Server, message string) error {
	env, server := d.ServerEnv(), handoff.Model("Server", s.ID)
	if err := env.Notify(ctx, s.TeamID, `Server\DockerCleanupSuccess`, handoff.Args{"server": server, "message": message}); err != nil {
		return err
	}
	if failed, err := env.Unthrottle(ctx, s.ID, `Server\DockerCleanupFailed`); err != nil || !failed {
		return err
	}
	settings, err := notify.Settings(ctx, d)
	if err != nil {
		return err
	}
	return env.Notify(ctx, s.TeamID, "ScheduledJobRecovered", handoff.Args{
		"failureEvent": "docker_cleanup_failure",
		"title":        "Docker cleanup job works again on " + s.Name + ".",
		"webhookEvent": "docker_cleanup_recovered",
		"url":          notify.BaseURL(settings) + "/server/" + s.UUID,
		"webhookData":  map[string]any{"server_name": s.Name, "server_uuid": s.UUID},
		"resource":     server,
	})
}

// dockerCleanupFailed ends the execution of a run that did not reach its own error handling, for example after a timeout.
func dockerCleanupFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	a, err := readCleanupArgs(raw)
	if err != nil {
		return err
	}
	if apiwrite.Bool(a.OccurrenceUUID) {
		if err := (schedule.Deliveries{Deps: d}).Fail(ctx, *a.OccurrenceUUID, live.ID(ctx)); err != nil {
			return err
		}
	}
	env := d.ServerEnv()
	text, found, err := env.Cache.Get(ctx, executionKey(ctx))
	if err != nil || !found {
		return err // This run waited for another cleanup and never started. It must not fail the other one.
	}
	if err := env.Cache.Forget(ctx, executionKey(ctx)); err != nil {
		return err
	}
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return err
	}
	message := remote.Redact(cause.Error(), nil, nil)
	result, err := d.DB.ExecContext(ctx, `UPDATE docker_cleanup_executions SET status='failed', message=$2, finished_at=$3::timestamp, updated_at=$3::timestamp
 WHERE id=$1 AND status='running' AND finished_at IS NULL`, id, message, stamp(d))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if err := env.Push(ctx, `App\Events\DockerCleanupDone`, handoff.Args{"execution": handoff.Model("DockerCleanupExecution", id)}); err != nil {
		return err
	}
	server, err := stopping.LoadServer(ctx, d.DB, a.Server.ID, true)
	if err != nil || server == nil {
		return err
	}
	return cleanupFailure(ctx, d, server, message)
}

func cleanupDockerAction(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	a, err := readCleanupArgs(raw)
	if err != nil {
		return err
	}
	server, err := stopping.LoadServer(ctx, d.DB, a.Server.ID, true)
	if err != nil {
		return err
	}
	if server == nil {
		return live.ErrMissingModel
	}
	run := cleanupRun{Deps: d, server: server, deadline: d.Now().Add(cleanupDeadline)}
	if err := run.settings(ctx); err != nil {
		return err
	}
	if a.OnlyAboveThreshold {
		usage, err := run.diskUsage(ctx)
		if err != nil {
			return err
		}
		if number, err := strconv.ParseInt(usage.Text, 10, 64); err == nil && !usage.Null && number < run.threshold {
			return nil
		}
	}
	_, err = run.cleanUp(ctx, a.DeleteUnusedVolumes, a.DeleteUnusedNetworks, a.PruneBuildCacheDuringDeployment)
	return err
}

// job is the work of DockerCleanupJob between the start and the end of its execution.
func (c *cleanupRun) job(ctx context.Context, a cleanupArgs) (status, message string, log []any, err error) {
	if !c.ServerEnv().Functional(c.server.Server) {
		return "failed", "Server is not functional (unreachable, unusable, or disabled)", nil, nil
	}
	if err := c.settings(ctx); err != nil {
		return "", "", nil, err
	}
	before, err := c.diskUsage(ctx)
	if err != nil {
		return "", "", nil, err
	}
	forced := a.ManualCleanup || c.force
	known := before.Text != "" && !before.Null
	used, _ := strconv.ParseInt(before.Text, 10, 64)
	if !forced && known && used < c.threshold {
		return "success", "No cleanup needed for " + c.server.Name, nil, nil
	}
	if log, err = c.cleanUp(ctx, a.DeleteUnusedVolumes, a.DeleteUnusedNetworks, a.ManualCleanup); err != nil {
		return "", "", nil, err
	}
	if !forced && !known {
		message = "Docker cleanup job executed successfully, but no disk usage could be determined."
	} else {
		after, err := c.diskUsage(ctx)
		if err != nil {
			return "", "", nil, err
		}
		message = "Disk usage before: " + before.Text + "%, Disk usage after: " + after.Text + "%."
		left, parseErr := strconv.ParseInt(after.Text, 10, 64)
		switch {
		case a.ManualCleanup:
			message = "Manual Docker cleanup job executed successfully. " + message
		case c.force:
			message = "Forced Docker cleanup job executed successfully. " + message
		case parseErr != nil && !after.Null:
			return "", "", nil, errors.New("Unsupported operand types: string - string")
		case used > left:
			message = fmt.Sprintf("Saved %d%% disk space. %s", used-left, message)
		default:
			message = "Docker cleanup job executed successfully, but no disk space was saved. " + message
		}
	}
	if c.kept != "" {
		message += " " + c.kept
	}
	if log == nil {
		log = []any{}
	}
	return "success", message, log, nil
}

// cleanupRun is one run of CleanupDocker.
type cleanupRun struct {
	*live.Deps
	server   *stopping.Server
	deadline time.Time
	kept     string // Why the build cache stays.

	force, noRetention        bool
	threshold, dynamicTimeout int64
}

func (c *cleanupRun) settings(ctx context.Context) error {
	return c.DB.QueryRowContext(ctx, `SELECT coalesce(force_docker_cleanup, false), coalesce(disable_application_image_retention, false),
 coalesce(docker_cleanup_threshold, 0), coalesce(dynamic_timeout, 3600) FROM server_settings WHERE id=$1`, c.server.Settings.ID).
		Scan(&c.force, &c.noRetention, &c.threshold, &c.dynamicTimeout)
}

func (c *cleanupRun) diskUsage(ctx context.Context) (remote.Output, error) {
	return c.Remote.Run(ctx, c.server.Server.Server, []string{"df / --output=pcent | tr -cd 0-9"}, remote.Opts{IgnoreErrors: true})
}

// run sends one command with the time that is left. Its errors are ignored.
func (c *cleanupRun) run(ctx context.Context, command string) (remote.Output, error) {
	left := c.deadline.Sub(c.Now())
	if left < time.Second {
		return remote.Output{}, fmt.Errorf("Docker cleanup did not finish within %.0f seconds. The remaining cleanup commands were not run.", cleanupDeadline.Seconds())
	}
	return c.Remote.Run(ctx, c.server.Server.Server, []string{command}, remote.Opts{IgnoreErrors: true, Timeout: time.Duration(math.Floor(left.Seconds())) * time.Second})
}

func entry(command, output string) *apiwrite.Map {
	return apiwrite.M("command", command, "output", output)
}

// cleanUp is CleanupDocker::handle(). It returns the log of the commands.
func (c *cleanupRun) cleanUp(ctx context.Context, volumes, networks, pruneDuringDeployment bool) ([]any, error) {
	version, err := helperVersion(ctx, c.Deps)
	if err != nil {
		return nil, err
	}
	image, err := helperImage(ctx, c.Deps)
	if err != nil {
		return nil, err
	}
	rclone, err := backupstorage.RcloneImage(ctx, c.Deps)
	if err != nil {
		return nil, err
	}
	applications, err := c.applications(ctx)
	if err != nil {
		return nil, err
	}
	log, err := c.removeApplicationImages(ctx, applications)
	if err != nil {
		return nil, err
	}
	enabled, err := imagescan.Enabled(ctx, c.DB, c.server.ID)
	if err != nil {
		return nil, err
	}
	var keep []string
	if enabled {
		keep = imagescan.PinnedImages()
	}
	runners, err := loadRunnerConfigs(ctx, c.DB, "server_id=$1 AND is_enabled", c.server.ID)
	if err != nil {
		return nil, err
	}
	for _, runner := range runners {
		keep = append(keep, runner.image)
		if runner.dockerMode != "none" {
			keep = append(keep, cmp.Or(config.Get().Images.RunnerDind, "docker:29.8-dind"))
		}
	}
	commands := []string{pruneContainers, pruneImages(applications, version, rclone, keep...)}
	var deployment sql.NullString
	if !pruneDuringDeployment {
		// Pruning the build caches fails a build that uses them. A deployment without a log for longer than its timeout is stuck.
		err := c.DB.QueryRowContext(ctx, `SELECT deployment_uuid FROM application_deployment_queues WHERE (server_id=$1 OR build_server_id=$1) AND `+activeStatus+
			` AND updated_at>=$2::timestamp LIMIT 1`, c.server.ID, c.activeSince()).Scan(&deployment)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if deployment.Valid {
		c.kept = "Skipped: the build cache was not pruned because deployment " + deployment.String + " is queued or running on this server."
		log = append(log, entry("docker builder prune, docker buildx prune", c.kept))
	} else {
		commands = append(commands, "docker builder prune -af", railpackCommand(c.server, image+":"+version, pruneRailpack))
	}
	commands = append(commands, "docker images --format '{{.Repository}}:{{.Tag}}' | "+
		"grep -E '(^|/)coollabsio/(coolify-helper|coolify-realtime|sentinel):' | "+
		"grep -v -E ':<none>$|(^|/)coollabsio/coolify-helper:"+escapeERE(version)+"$' | "+
		"xargs -r docker rmi 2>/dev/null || true")
	if volumes {
		commands = append(commands, "docker volume prune -af")
	}
	if networks {
		commands = append(commands, "docker network prune -f")
	}
	for _, command := range commands {
		out, err := c.run(ctx, command)
		if err != nil {
			return nil, err
		}
		if !out.Null {
			log = append(log, entry(command, remote.Redact(out.Text, nil, nil)))
		}
	}
	return log, c.Cache().Put(ctx, "docker-cleanup-last-run-"+c.server.UUID, "1", time.Hour)
}

func (c *cleanupRun) activeSince() string {
	return c.Now().Add(-time.Duration(c.dynamicTimeout) * time.Second).UTC().Format(time.DateTime)
}

const pruneRailpack = "if DOCKER_CONFIG=/root/.docker docker buildx inspect coolify-railpack >/dev/null 2>&1; then " +
	"exec 8>/root/.docker/buildx/coolify-railpack-bootstrap.lock; flock -x 8; DOCKER_CONFIG=/root/.docker docker buildx inspect --bootstrap coolify-railpack >/dev/null 2>&1; flock -u 8; " +
	"DOCKER_CONFIG=/root/.docker docker buildx prune --builder coolify-railpack -af; fi"

// pruneContainers removes the stopped containers of Coolify, except the proxy and the containers of resources. docker
// container prune excludes only a container that has all of its label!= filters, so the shell filters the list.
const pruneContainers = `docker ps -a --filter status=created --filter status=exited --filter status=dead --filter label=coolify.managed=true --format '{{.ID}} coolify.proxy={{.Label "coolify.proxy"}} coolify.type={{.Label "coolify.type"}}' | ` +
	`grep -v -E 'coolify\.proxy=true |coolify\.type=(database|application|service)$' | awk '{print $1}' | xargs -r docker rm`

// cleanedApplication is an application on the server.
type cleanedApplication struct {
	id         int64
	repository string
	keep       int64
}

func (c *cleanupRun) applications(ctx context.Context) ([]cleanedApplication, error) {
	rows, err := c.DB.QueryContext(ctx, `SELECT a.id, coalesce(a.docker_registry_image_name, a.uuid), coalesce(t.docker_images_to_keep, 2) FROM (
 SELECT id, 0 AS n FROM applications WHERE `+apiwrite.OnServer+`
 UNION ALL SELECT id, 1 FROM applications WHERE id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1)
) o JOIN applications a ON a.id=o.id LEFT JOIN application_settings t ON t.application_id=a.id WHERE a.deleted_at IS NULL ORDER BY o.n, a.id`, c.server.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cleanedApplication
	for rows.Next() {
		var a cleanedApplication
		if err := rows.Scan(&a.id, &a.repository, &a.keep); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// pruneImages deletes the unused images that are not images of an application, not the current helper and rclone images,
// and not images with the coolify.managed label. docker rmi keeps an image that a container uses.
func pruneImages(applications []cleanedApplication, version, rclone string, features ...string) string {
	pattern := "((^|/)coollabsio/coolify-helper:" + escapeERE(version) + "$)|(" + listPattern(rclone) + ")"
	for _, image := range features {
		pattern += "|(" + listPattern(image) + ")"
	}
	filter := "grep -v -E " + remote.Quote(pattern)
	if len(applications) > 0 {
		var names []string
		seen := map[string]bool{}
		for _, a := range applications {
			if !seen[a.repository] {
				seen[a.repository] = true
				names = append(names, escapeERE(a.repository))
			}
		}
		filter += " | grep -v -E " + remote.Quote("^("+strings.Join(names, "|")+")[_:@].+")
	}
	return `docker images --digests --filter dangling=true --format '{{if eq .Repository "<none>"}}{{.ID}}{{else}}{{.Repository}}@{{.Digest}}{{end}}' | ` + filter + ` | xargs -r docker rmi 2>/dev/null || true
docker images --digests --format '{{if eq .Tag "<none>"}}{{.Repository}}@{{.Digest}}{{else}}{{.Repository}}:{{.Tag}}{{end}}' | grep -v '<none>' | ` + filter +
		` | xargs -r -I {} sh -c 'docker inspect --format "{{index .Config.Labels \"coolify.managed\"}}" "{}" 2>/dev/null | grep -q true || docker rmi "{}" 2>/dev/null' || true`
}
