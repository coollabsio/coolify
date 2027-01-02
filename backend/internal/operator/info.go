package operator

import (
	"bufio"
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/config"
	"app/internal/database"
	"app/internal/remote"
	"app/internal/runtimestore"
	"app/internal/sqltext"
)

func init() {
	add(Command{Name: "about", Help: "Display basic information about this installation", Run: about})
	add(Command{Name: "env", Offline: true, Help: "Display the current environment", Run: func(c *Console) error {
		c.Line("The application environment is [%s].", config.Get().App.Env)
		return nil
	}})
	add(Command{Name: "config:show", Input: "{config : The name of the setting, for example api.rate_limit}", Offline: true, Help: "Display one of the settings that are no secret", Run: showSetting})
	add(Command{Name: "key:generate", Input: "{--show : Display the key instead of modifying files}", Offline: true, Help: "Create a new application key", Run: func(c *Console) error {
		if !c.Flag("show") {
			return c.Fail("Use --show, and set APP_KEY yourself. To change the key of an installation, use app-key:reencrypt.")
		}
		key := make([]byte, 32)
		rand.Read(key)
		c.Line("base64:%s", base64.StdEncoding.EncodeToString(key))
		return nil
	}})
	add(Command{Name: "logs:scheduled", Offline: true, Help: "View scheduled backups and tasks logs of Coolify versions with PHP", Run: scheduledLogs,
		Input: `{--lines=50 : Number of lines to display} {--follow : Not available} {--date= : Specific date (Y-m-d format, defaults to today)}
 {--task-name= : Filter by task name (partial match)} {--task-id= : Filter by task ID} {--backup-name= : Filter by backup name (partial match)} {--backup-id= : Filter by backup ID}
 {--errors : View error logs only} {--all : View both normal and error logs} {--hourly : Filter hourly jobs} {--daily : Filter daily jobs} {--weekly : Filter weekly jobs}
 {--monthly : Filter monthly jobs} {--frequency= : Filter by specific cron expression}`})
	for name, service := range map[string]string{"horizon": "worker", "horizon:work": "worker", "queue:work": "worker", "schedule:work": "worker, which also runs the schedule", "reverb:start": "realtime server"} {
		add(Command{Name: name, Input: "{words?*}", Offline: true, Help: "Not needed: the container runs the " + service, Run: func(c *Console) error {
			return c.Fail("The container already runs the %s as a service. A second one is not needed.", service)
		}})
	}
}

func about(c *Console) error {
	engine, version, query := "PostgreSQL", "", sqltext.SQL(`SHOW server_version`)
	if database.IsSQLite(config.Get().Database.URL) {
		engine, query = "SQLite", `SELECT sqlite_version()`
	}
	if err := c.DB.QueryRowContext(c, query).Scan(&version); err != nil {
		return err
	}
	kind := "Self-hosted"
	if c.Instance.Cloud {
		kind = "Coolify Cloud"
	}
	redis := "reachable"
	if runtimestore.Of(c.Redis) != nil {
		redis = "not used"
	} else if c.Redis.Ping(c).Err() != nil {
		redis = "not reachable"
	}
	app := config.Get().App
	c.Table([]string{"Setting", "Value"}, [][]string{{"Coolify version", c.Instance.Version}, {"Instance", kind}, {"Environment", string(app.Env)}, {"URL", app.URL},
		{engine, version}, {"Redis", redis}})
	return nil
}

// Secrets are not in this list, because the output of a command ends in logs and issues.
var shown = map[string]func(s *config.Settings) string{
	"app.name":                      func(s *config.Settings) string { return s.App.Name },
	"app.env":                       func(s *config.Settings) string { return string(s.App.Env) },
	"app.url":                       func(s *config.Settings) string { return s.App.URL },
	"api.rate_limit":                func(s *config.Settings) string { return strconv.Itoa(s.API.Rate) },
	"api.failed_request_rate_limit": func(s *config.Settings) string { return strconv.Itoa(s.API.FailedRate) },
	"session.driver":                func(s *config.Settings) string { return s.Session.Driver },
	"session.lifetime":              func(s *config.Settings) string { return strconv.Itoa(int(s.Session.Lifetime / time.Minute)) },
	"constants.coolify.version":     func(s *config.Settings) string { return s.Version },
}

func showSetting(c *Console) error {
	name := c.Text("config")
	value, ok := shown[name]
	if !ok {
		names := []string{}
		for name := range shown {
			names = append(names, name)
		}
		slices.Sort(names)
		return c.Fail("%s is not available. This command shows only: %s", name, strings.Join(names, ", "))
	}
	c.Line("  %s %s %s", name, strings.Repeat(".", max(1, 60-len(name))), value(config.Get()))
	return nil
}

var day = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// scheduledLogs reads the files that PHP wrote. The Go worker saves each run in the database, and its messages are in the log of
// the container.
func scheduledLogs(c *Console) error {
	date := cmp.Or(c.Text("date"), time.Now().UTC().Format(time.DateOnly))
	if !day.MatchString(date) {
		c.Line("Invalid date format. Use Y-m-d (e.g. 2025-01-31).")
		return Exit(2)
	}
	const now = "Coolify no longer writes these files. See the runs on the page of the task or backup, or with scheduled:diagnostics. The messages of the worker are in: docker logs coolify"
	if c.Flag("follow") {
		return c.Fail(now)
	}
	directory, names := filepath.Join(remote.ConfigFromEnv().StorageDir, "logs"), []string{"scheduled-" + date + ".log"}
	switch failed := "scheduled-errors-" + date + ".log"; {
	case c.Flag("errors"):
		names = []string{failed}
	case c.Flag("all"):
		names = append(names, failed)
	}
	filter, err := scheduledFilter(c)
	if err != nil {
		return err
	}
	var lines []string
	found := false
	for _, name := range names {
		last, err := lastLines(filepath.Join(directory, name), c.Number("lines"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		found = true
		lines = append(lines, last...)
	}
	if !found {
		c.Line("No logs found for date %s", date)
		files, err := fs.Glob(os.DirFS(directory), "scheduled-*.log")
		if err != nil {
			return err
		}
		for _, file := range files {
			c.Line("  - %s", file)
		}
		c.Line(now)
		return nil
	}
	if len(names) > 1 {
		slices.Sort(lines)
	}
	for _, line := range lines {
		if filter == nil || filter.MatchString(line) {
			c.Line("%s", line)
		}
	}
	return nil
}

func lastLines(path string, count int) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var lines []string
	in := bufio.NewScanner(file)
	in.Buffer(nil, 16<<20)
	for in.Scan() {
		if lines = append(lines, in.Text()); len(lines) > max(count, 0) {
			lines = lines[1:]
		}
	}
	return lines, in.Err()
}

func scheduledFilter(c *Console) (*regexp.Regexp, error) {
	var parts []string
	for name, format := range map[string]string{"task-name": `"task_name":"[^"]*%s[^"]*"`, "task-id": `"task_id":%s`, "backup-name": `"backup_name":"[^"]*%s[^"]*"`, "backup-id": `"backup_id":%s`, "frequency": `"frequency":"%s"`} {
		if text := c.Text(name); text != "" {
			parts = append(parts, fmt.Sprintf(format, regexp.QuoteMeta(text)))
		}
	}
	for name, pattern := range map[string]string{"hourly": `0 \* \* \* \*|@hourly`, "daily": `0 0 \* \* \*|@daily|@midnight`, "weekly": `0 0 \* \* [0-6]|@weekly`, "monthly": `0 0 1 \* \*|@monthly`} {
		if c.Flag(name) {
			parts = append(parts, `"frequency":"(`+pattern+`)"`)
		}
	}
	if len(parts) == 0 {
		return nil, nil
	}
	return regexp.Compile(strings.Join(parts, "|"))
}
