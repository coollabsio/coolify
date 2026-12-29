package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/cleanup"
	"app/internal/config"
	"app/internal/database"
	"app/internal/dns"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/projectconfig"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
	"github.com/jackc/pgx/v5"
)

func init() {
	add(Command{Name: "cleanup:redis", Input: `{--dry-run : Show what would be deleted without actually deleting} {--skip-overlapping : Skip overlapping queue cleanup}
 {--clear-locks : Clear stale WithoutOverlapping locks} {--restart : Coolify starts now, so no job runs}`,
		Help: "Cleanup Redis (Horizon jobs, metrics, overlapping queues, cache locks, and related data)", Run: cleanupRedis})
	add(Command{Name: "cleanup:database", Input: "{--yes : Delete the rows instead of a dry run} {--keep-days= : Days to keep the rows, 60 by default}", Help: "Cleanup database", Run: cleanupDatabase})
	add(Command{Name: "cleanup:names", Input: `{--dry-run : Preview changes without applying them} {--model= : Clean specific model (e.g., Project, Server)}
 {--backup : Create database backup before changes} {--force : Skip confirmation prompt}`, Help: "Sanitize name fields by removing dangerous characters", Run: cleanupNames})
	add(Command{Name: "cleanup:deployment-queue", Input: "{--team-id= : The team of the servers}", Help: "Cleanup application deployment queue.", Run: cleanupDeployments})
	add(Command{Name: "check:deployment-queue", Input: "{--force : Ask no question} {--seconds=3600 : The age of a stuck deployment}", Help: "Check application deployment queue.", Run: checkDeployments})
	add(Command{Name: "search:clear", Input: "{--team= : Clear cache for specific team ID} {--all : Clear cache for all teams}", Help: "Clear the global search cache for testing or manual refresh", Run: clearSearch})
	// The schedule runs these too. They print no counts, but the log names each failure.
	for _, c := range []struct {
		name, input, help, done string
		run                     func(ctx context.Context, d *live.Deps) error
	}{
		{"cleanup:stucked-resources", "", "Cleanup Stucked Resources", "Cleaned up the stuck resources.", cleanup.StuckResources},
		{"cleanup:unreachable-servers", "", "Cleanup Unreachable Servers (7 days)", "Stopped the checks of servers that were unreachable for 7 days.", cleanup.UnreachableServers},
		{"cleanup:database-import-uploads", "", "Delete staged database import uploads and static site archives (on the instance or in S3) that were not used within a day", "Deleted the old staged uploads.", cleanup.Uploads},
		{"uploads:clear", "", "Clears the chunks upload directory. Deletes only .part objects.", "Deleted the old upload chunks.", cleanup.Chunks},
		{"project-config:release-stuck", "", "Mark coolify.json applies that did not finish as failed, and apply planned revisions whose job was lost", "Released the stuck revisions.",
			func(ctx context.Context, d *live.Deps) error {
				return projectconfig.ReleaseStuck(ctx, d.Write, d.Now())
			}},
		{"dns:release-orphaned-records", "", "Release managed DNS records whose resources no longer exist (owned records are deleted at the DNS provider)", "Processed the orphaned managed DNS records.",
			func(ctx context.Context, d *live.Deps) error { return dns.ReleaseOrphans(ctx, d.Write, d.Now()) }},
	} {
		add(Command{Name: c.name, Input: c.input, Help: c.help, Run: func(console *Console) error {
			if err := c.run(console, console.Deps); err != nil {
				return err
			}
			console.Line(c.done)
			return nil
		}})
	}
	add(Command{Name: "sanctum:prune-expired", Input: "{--hours=24 : The number of hours to retain expired Sanctum tokens}", Help: "Prune tokens expired for more than specified number of hours", Run: pruneTokens})
}

func cleanupRedis(c *Console) error {
	dryRun := c.Flag("dry-run")
	// PHP also tries to mark the Horizon jobs of stopped workers as failed, but its scan of Redis finds no key.
	n, err := cleanup.RedisWith(c, c.Deps, cleanup.RedisOptions{DryRun: dryRun, SkipOverlapping: c.Flag("skip-overlapping"), ClearLocks: c.Flag("clear-locks"), Restart: c.Flag("restart")})
	if err != nil {
		return err
	}
	if dryRun {
		c.Line("Redis cleanup: would delete %d items", n)
	} else {
		c.Line("Redis cleanup: deleted %d items", n)
	}
	return nil
}

func cleanupDatabase(c *Console) error {
	if c.Flag("yes") {
		c.Line("Running database cleanup...")
	} else {
		c.Line("Running database cleanup in dry-run mode...")
	}
	days := 60
	if c.Has("keep-days") {
		days = c.Number("keep-days")
	}
	c.Line("Keep days: %d", days)
	return cleanup.DatabaseWith(c, c.Deps, cleanup.DatabaseOptions{Delete: c.Flag("yes"), KeepDays: days, Found: func(table string, rows int64) {
		c.Line("Delete %d entries from %s.", rows, table)
	}})
}

func pruneTokens(c *Console) error {
	hours := c.Number("hours")
	if _, err := c.DB.ExecContext(c, `DELETE FROM personal_access_tokens WHERE expires_at < $1::timestamp - make_interval(hours => $2)`, c.stamp(), hours); err != nil {
		return err
	}
	c.Line("Tokens expired for more than [%d hours] pruned successfully.", hours)
	return nil
}

// named are the models of cleanup:names. The third text tells that a deleted row stays in the table.
var named = []struct {
	model, table string
	trashed      bool
}{
	{"Project", "projects", false}, {"Environment", "environments", false}, {"Application", "applications", true}, {"Service", "services", true}, {"Server", "servers", true}, {"Team", "teams", false},
	{"StandalonePostgresql", "standalone_postgresqls", true}, {"StandaloneMysql", "standalone_mysqls", true}, {"StandaloneRedis", "standalone_redis", true}, {"StandaloneMongodb", "standalone_mongodbs", true},
	{"StandaloneMariadb", "standalone_mariadbs", true}, {"StandaloneKeydb", "standalone_keydbs", true}, {"StandaloneDragonfly", "standalone_dragonflies", true}, {"StandaloneClickhouse", "standalone_clickhouses", true},
	{"StandaloneInfluxdb", "standalone_influxdbs", true}, {"StandaloneSqlite", "standalone_sqlites", true}, {"S3Storage", "s3_storages", false}, {"Tag", "tags", false}, {"PrivateKey", "private_keys", false}, {"ScheduledTask", "scheduled_tasks", false},
}

// cleanName does what the command does in PHP. Its pattern for forbidden characters never matches, so it only cleans the
// white space.
func cleanName(name string) string {
	clean := phpvalue.Trim(strings.Join(strings.FieldsFunc(" "+name+" ", func(r rune) bool { return strings.ContainsRune(" \t\n\v\f\r", r) }), " "))
	if clean == "" || clean == "0" {
		return "sanitized-item"
	}
	return clean
}

func cleanupNames(c *Console) error {
	models := named
	if filter := c.Text("model"); filter != "" {
		at := slices.IndexFunc(named, func(m struct {
			model, table string
			trashed      bool
		}) bool {
			return m.model == filter
		})
		if at < 0 {
			var names []string
			for _, m := range named {
				names = append(names, m.model)
			}
			c.Line("Unknown model: %s", filter)
			return c.Fail("Available models: %s", strings.Join(names, ", "))
		}
		models = named[at : at+1]
	}
	dryRun := c.Flag("dry-run")
	if c.Flag("backup") && !dryRun {
		if err := c.dumpDatabase(); err != nil {
			return err
		}
	}
	type change struct {
		Model, Original, Sanitized string
		ID                         int64
	}
	var changes []change
	processed := 0
	for _, m := range models {
		query := "SELECT id,name FROM " + m.table + " WHERE name IS NOT NULL"
		if m.trashed {
			query += " AND deleted_at IS NULL"
		}
		rows, err := c.DB.QueryContext(c, query+" ORDER BY id")
		if err != nil {
			return err
		}
		start := len(changes)
		for rows.Next() {
			one := change{Model: m.model}
			if err := rows.Scan(&one.ID, &one.Original); err != nil {
				rows.Close()
				return err
			}
			processed++
			if one.Sanitized = cleanName(one.Original); one.Sanitized != one.Original {
				changes = append(changes, one)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, one := range changes[start:] {
			if dryRun {
				c.Line("  %s #%d:", one.Model, one.ID)
				c.Line("    From: %q", one.Original)
				c.Line("    To:   %q", one.Sanitized)
			} else if _, err := c.DB.ExecContext(c, "UPDATE "+m.table+" SET name=$2,updated_at=$3 WHERE id=$1", one.ID, one.Sanitized, c.stamp()); err != nil {
				return err
			}
		}
	}
	if dryRun {
		c.Line("Name cleanup: would sanitize %d records", len(changes))
		return nil
	}
	if len(changes) > 0 {
		now := c.Now().UTC().Format("2006-01-02T15:04:05.000000Z")
		list := make([]any, len(changes))
		for i, one := range changes {
			list[i] = apiwrite.M("model", one.Model, "id", one.ID, "original", one.Original, "sanitized", one.Sanitized, "timestamp", now)
		}
		var record bytes.Buffer
		text, err := apiwrite.Encode(apiwrite.M("timestamp", now, "total_processed", processed, "total_cleaned", len(changes), "changes", list))
		if err == nil {
			err = json.Indent(&record, text, "", "    ")
			record.WriteByte('\n')
		}
		if err == nil {
			err = appendFile(filepath.Join(remote.ConfigFromEnv().StorageDir, "logs/name-cleanup.log"), record.Bytes())
		}
		if err != nil {
			log.Printf("operator: cannot write the log of the name cleanup: %v", err)
		}
	}
	c.Line("Name cleanup: sanitized %d records", len(changes))
	return nil
}

// dumpDatabase writes a backup. The command stops when that fails.
func (c *Console) dumpDatabase() error {
	path := filepath.Join(remote.ConfigFromEnv().StorageDir, "backups/name-cleanup-backup-"+c.Now().UTC().Format("2006-01-02-15-04-05"))
	if database.IsSQLite(config.Get().Database.URL) {
		path += ".sqlite"
	} else {
		path += ".sql"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if address := config.Get().Database.URL; database.IsSQLite(address) {
		if err := database.CopySQLite(c, address, path); err != nil {
			return fmt.Errorf("cannot create the backup, so nothing was changed: %w", err)
		}
		c.Line("Created the backup %s", path)
		return nil
	}
	dump := exec.CommandContext(c, "pg_dump", "--file", path)
	settings, err := pgx.ParseConfig(config.Get().Database.URL)
	if err != nil {
		return errors.New("cannot read the settings of the database")
	}
	// The password is not in the arguments, which other users of the host can read.
	dump.Env = append(os.Environ(), "PGHOST="+settings.Host, fmt.Sprintf("PGPORT=%d", settings.Port), "PGUSER="+settings.User, "PGPASSWORD="+settings.Password, "PGDATABASE="+settings.Database)
	if out, err := dump.CombinedOutput(); err != nil {
		return fmt.Errorf("cannot create the backup, so nothing was changed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	c.Line("Created the backup %s", path)
	return nil
}

func appendFile(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return cmpErr(err, file.Close())
}

// deployment is one row of the queue that a command ends.
type deployment struct {
	id      int64
	uuid    string
	server  *int64
	created string
}

func (c *Console) deployments(where string, args ...any) ([]deployment, error) {
	rows, err := c.DB.QueryContext(c, `SELECT id,deployment_uuid,server_id,to_char(created_at,'YYYY-MM-DD HH24:MI:SS') FROM application_deployment_queues WHERE status IN ('in_progress','queued') AND `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []deployment
	for rows.Next() {
		var d deployment
		if err := rows.Scan(&d.id, &d.uuid, &d.server, &d.created); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (c *Console) failDeployment(d deployment) error {
	return c.Write.InTx(c, func(u *apiwrite.Unit) error {
		row, err := models.Load[models.ApplicationDeploymentQueue](u.Ctx, "id=$1 AND status IN ('in_progress','queued')", d.id)
		if err != nil || row == nil {
			return err
		}
		return models.Update(u.Ctx, row, apiwrite.M("status", "failed"))
	})
}

// cleanupDeployments quotes the name of the container, which PHP does not.
func cleanupDeployments(c *Console) error {
	if !c.Has("team-id") {
		c.Line("Nothing was changed. Name the team with --team-id.")
		return nil
	}
	list, err := c.deployments("EXISTS(SELECT 1 FROM servers s WHERE s.id=server_id AND s.deleted_at IS NULL AND s.team_id=$1)", c.Number("team-id"))
	if err != nil {
		return err
	}
	for _, d := range list {
		if err := c.failDeployment(d); err != nil {
			return err
		}
		if err := c.runOn(*d.server, "docker rm -f "+quote(d.uuid)); err != nil {
			log.Printf("operator: cannot remove the container of deployment %d: %v", d.id, err)
		}
	}
	c.Line("Marked %d deployments as failed.", len(list))
	return nil
}

func checkDeployments(c *Console) error {
	seconds := c.Number("seconds")
	list, err := c.deployments("created_at <= $1::timestamp - make_interval(secs => $2)", c.stamp(), seconds)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		c.Line("No deployments found in the last %d seconds.", seconds)
		return nil
	}
	c.Line("Found %d deployments created in the last %d seconds.", len(list), seconds)
	for _, d := range list {
		c.Line("Deployment %d created at %s is older than %d seconds. Setting status to failed.", d.id, d.created, seconds)
		if !c.Flag("force") {
			if yes, err := c.Confirm("Do you want to cancel this deployment?", true); err != nil {
				return err
			} else if !yes {
				continue
			}
		}
		if err := c.failDeployment(d); err != nil {
			return err
		}
		if d.server == nil {
			continue
		}
		server, err := serverstate.Load(c, c.DB, *d.server)
		if err != nil || !server.Functional() {
			continue
		}
		if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
			_, err := activity.Start(u, server.Server, []string{"docker rm -f " + quote(d.uuid)}, activity.Options{})
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

func clearSearch(c *Console) error {
	condition, args := "true", []any{}
	if !c.Flag("all") {
		if c.Text("team") == "" || c.Text("team") == "0" {
			return c.Fail("No authenticated user found. Use --team=ID or --all option.")
		}
		condition, args = "id=$1", []any{c.Number("team")}
	}
	teams, err := models.List[models.Team](c, "id", condition, args...)
	if err != nil {
		return err
	}
	for _, team := range teams {
		if err := c.Redis.Del(c, fmt.Sprintf("%sglobal_search_items_%d", c.CachePrefix, team.ID)).Err(); err != nil {
			return err
		}
	}
	switch count := len(teams); {
	case c.Flag("all") && count == 0:
		c.Line("No teams found.")
	case c.Flag("all"):
		c.Line("✓ Cleared global search cache for %d team(s)", count)
	case count == 0:
		return c.Fail("Team with ID %d not found.", c.Number("team"))
	default:
		c.Line("✓ Cleared global search cache for team: %s (ID: %d)", teams[0].Name, c.Number("team"))
	}
	return nil
}
