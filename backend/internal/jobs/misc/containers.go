package misc

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/internal/stopping"
	"app/models"
)

func init() {
	live.Register("CleanupHelperContainersJob", cleanupHelperContainersJob, live.Options{Unique: &live.Unique{ID: cleanupServerUUID, For: time.Hour, DelayedApart: true}})
	live.Register("CleanupOrphanedPreviewContainersJob", cleanupOrphanedPreviewContainersJob, live.Options{
		Timeout: 10 * time.Minute, Unique: &live.Unique{For: 10 * time.Minute},
		Overlap: &live.Overlap{ExpireAfter: 10 * time.Minute, Key: func(context.Context, *live.Deps, json.RawMessage) (string, error) {
			return "cleanup-orphaned-preview-containers", nil
		}},
	})
}

// dockerContainer is a line of docker ps.
type dockerContainer struct{ ID, Names, Labels, CreatedAt, Image string }

var helperImageName = regexp.MustCompile(`(^|/)coollabsio/coolify-helper(:|@)`)

// The job that starts an rclone container creates its execution before it, except a database import, which creates its
// activity right after it.
const rcloneMinAge = 15 * time.Minute

func cleanupHelperContainersJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ Server handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	server, err := stopping.LoadServer(ctx, d.DB, args.Server.ID, true)
	if err != nil {
		return err
	}
	if server == nil {
		return live.ErrMissingModel
	}
	if err := cleanupHelperContainers(ctx, d, server); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		notify.Internal(ctx, d, "CleanupHelperContainersJob failed with error: "+err.Error())
	}
	return nil
}

func cleanupHelperContainers(ctx context.Context, d *live.Deps, s *stopping.Server) error {
	short := func(command string) (string, error) {
		out, err := d.Remote.Run(ctx, s.Server.Server, []string{command}, remote.Opts{IgnoreErrors: true, Short: true})
		return out.Text, err
	}
	remove := func(c dockerContainer) error {
		_, err := short("docker container rm -f " + remote.Quote(c.ID))
		return err
	}
	// The upload and restore containers have the uuid of their backup or import in their name.
	transfers, err := apiwrite.Column[string](ctx, d.DB, `SELECT uuid FROM scheduled_database_backup_executions WHERE status='running'
 UNION ALL SELECT uuid FROM scheduled_volume_backup_executions WHERE status='running'
 UNION ALL SELECT properties->>'operation_uuid' FROM activity_log WHERE properties->>'operation'='database_import'
 AND properties->>'status' IN ('queued','in_progress') AND coalesce(properties->>'operation_uuid', '')<>''`)
	if err != nil {
		return err
	}

	out, err := short("docker container ps --format '{{json .}}'")
	if err != nil {
		return err
	}
	var helpers []dockerContainer
	for line := range strings.SplitSeq(out, "\n") {
		var c dockerContainer
		// A line that is no container, for example a warning, does not hide the others.
		if json.Unmarshal([]byte(line), &c) == nil && helperImageName.MatchString(c.Image) && strings.TrimSpace(c.ID) != "" && strings.TrimSpace(c.Names) != "" {
			helpers = append(helpers, c)
		}
	}
	if len(helpers) > 0 {
		var names []string
		for _, c := range helpers {
			names = append(names, c.Names)
		}
		finished, err := models.Pluck[models.ApplicationDeploymentQueue, string](d.Write.Context(ctx), "deployment_uuid", "", "deployment_uuid=ANY($1) AND status NOT IN ('in_progress','queued')", names)
		if err != nil {
			return err
		}
		for _, c := range helpers {
			upload, isUpload := strings.CutPrefix(c.Names, "backup-of-")
			if slices.Contains(finished, c.Names) || isUpload && !slices.Contains(transfers, upload) {
				if err := remove(c); err != nil {
					return err
				}
			}
		}
	}

	// An rclone container has the password or the SSH key of a storage.
	if out, err = short("docker container ps --filter label=coolify.type=rclone --format '{{json .}}'"); err != nil {
		return err
	}
	for line := range strings.SplitSeq(out, "\n") {
		var c dockerContainer
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &c) != nil || strings.TrimSpace(c.ID) == "" {
			continue
		}
		created, err := time.Parse("2006-01-02 15:04:05 -0700", c.CreatedAt[:min(25, len(c.CreatedAt))])
		if err != nil {
			return errors.New("Not enough data available to satisfy format")
		}
		if created.After(d.Now().Add(-rcloneMinAge)) {
			continue
		}
		if match := transferContainer.FindStringSubmatch(c.Names); match != nil && slices.Contains(transfers, match[1]) {
			continue
		}
		if err := remove(c); err != nil {
			return err
		}
	}
	return nil
}

var transferContainer = regexp.MustCompile(`^(?:backup-of|volume-backup|volume-upload|s3-restore|backup-decompress)-(.+)$`)

// cleanupOrphanedPreviewContainersJob removes the containers of previews that Coolify does not know anymore, for example
// after a webhook got lost.
func cleanupOrphanedPreviewContainersJob(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	query := sqltext.SQL(`SELECT s.id FROM servers s WHERE s.deleted_at IS NULL AND coalesce(s.ip, '')<>''
 AND EXISTS(SELECT 1 FROM server_settings t WHERE t.server_id=s.id AND t.is_usable AND t.is_reachable)`)
	if d.Instance.Cloud {
		query += ` AND EXISTS(SELECT 1 FROM subscriptions b WHERE b.team_id=s.team_id AND b.stripe_invoice_paid)`
	}
	servers, err := apiwrite.Column[int64](ctx, d.DB, query+` ORDER BY s.id`)
	if err != nil {
		notify.Internal(ctx, d, "CleanupOrphanedPreviewContainersJob failed with error: "+err.Error())
		return nil
	}
	for _, id := range servers {
		if err := cleanupOrphanedPreviews(ctx, d, id); err != nil {
			warn("cannot clean up the preview containers on server %d", id)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

func cleanupOrphanedPreviews(ctx context.Context, d *live.Deps, id int64) error {
	server, err := stopping.LoadServer(ctx, d.DB, id, false)
	if err != nil || server == nil || !d.ServerEnv().Functional(server.Server) {
		return err
	}
	out, err := run(ctx, d, server, true, "docker ps -a --filter 'label=coolify.pullRequestId' --format '{{json .}}'")
	if err != nil {
		return err
	}
	var containers []dockerContainer
	for line := range strings.SplitSeq(out, "\n") {
		if !strings.HasPrefix(line, "{") { // A warning of the server is no container.
			continue
		}
		var c dockerContainer
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return err
		}
		containers = append(containers, c)
	}
	for _, c := range containers {
		orphaned, err := isOrphaned(ctx, d, id, c)
		if err != nil {
			return err
		}
		if !orphaned || c.Names == "" || c.Names == "0" {
			continue
		}
		if _, err := run(ctx, d, server, true, "docker rm -f "+remote.Quote(c.Names)); err != nil {
			warn("cannot remove an orphaned preview container on server %d", id)
		}
	}
	return nil
}

var pullRequestLabel = regexp.MustCompile(`(?:^|,)coolify\.pullRequestId=([0-9]+)`)

// isOrphaned reports a container of an application on this server whose preview does not exist. DeleteResourceJob removes
// the containers of a preview in the trash. Labels of the image can name more pull requests than the one of the container.
func isOrphaned(ctx context.Context, d *live.Deps, server int64, c dockerContainer) (bool, error) {
	var ids []int64
	for _, match := range pullRequestLabel.FindAllStringSubmatch(c.Labels, -1) {
		if id, _ := strconv.ParseInt(match[1], 10, 64); id != 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	uuid := applicationUUID(c.Labels)
	if len(ids) == 0 || uuid == "" {
		return false, nil
	}
	owners, err := apiwrite.Column[int64](ctx, d.DB, `SELECT a.id FROM applications a WHERE a.uuid=$2 AND (`+apiwrite.OnServer+`
 OR a.id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1))`, server, uuid)
	if err != nil || len(owners) == 0 {
		return false, err
	}
	var known int
	err = d.DB.QueryRowContext(ctx, `SELECT count(DISTINCT pull_request_id) FROM application_previews WHERE application_id=$1 AND pull_request_id=ANY($2)`, owners[0], ids).Scan(&known)
	return known < len(ids), err
}

// applicationUUID is containerOwnerUuid(). A container of an older version has only the ID of the application, which can
// differ after a server transfer, so the Compose project or stack names the application.
func applicationUUID(text string) string {
	labels := map[string]string{}
	line, _, _ := strings.Cut(text, "\n")
	for field := range strings.SplitSeq(line, ",") {
		if key, value, ok := strings.Cut(field, "="); ok {
			labels[key] = value
		}
	}
	uuid := labels["coolify.applicationUuid"]
	if _, legacy := labels["coolify.applicationId"]; legacy && strings.TrimSpace(uuid) == "" {
		var ok bool
		if uuid, ok = labels["com.docker.compose.project"]; !ok {
			uuid = labels["com.docker.stack.namespace"]
		}
	}
	if strings.TrimSpace(uuid) == "" {
		return ""
	}
	return uuid
}
