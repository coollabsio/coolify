package backups

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/compose/php"
	"app/internal/config"
	"app/internal/database"
	"app/internal/databaseops"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/live"
	notices "app/internal/notify"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/schedule"
	"app/internal/stopping"
	"app/internal/throttle"
	"app/models"
)

const (
	cleanupTimeout        = 60 * time.Second // Fits in the margin between the backup timeout and the worker timeout.
	databaseBackupFailed  = `App\Notifications\Database\BackupFailed`
	databaseBackupWarning = `App\Notifications\Database\BackupSuccessWithS3Warning`
)

func init() {
	live.Register("DatabaseBackupJob", databaseBackup, live.Options{
		Tries: 1, MaxExceptions: 1,
		Overlap: &live.Overlap{Key: databaseLock, Dropped: dropOccurrence},
		Limits: func(ctx context.Context, d *live.Deps, raw json.RawMessage) (time.Duration, time.Duration, error) {
			b, _, err := databaseJob(ctx, d, raw)
			if err != nil {
				return 0, 0, err
			}
			return seconds(b.timeout) + workerTimeoutMargin, seconds(b.timeout) + lockTimeoutMargin, nil
		},
		Failed: databaseBackupJobFailed,
	})
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func databaseLock(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	id, _, err := databaseArgs(raw)
	return "database-backup-" + itoa(id), err
}

func databaseJob(ctx context.Context, d *live.Deps, raw json.RawMessage) (*databaseSchedule, occurrence, error) {
	id, due, err := databaseArgs(raw)
	if err != nil {
		return nil, due, err
	}
	b, err := loadDatabaseSchedule(ctx, d, id)
	return b, due, err
}

func databaseBackup(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	b, due, err := databaseJob(ctx, d, raw)
	if err != nil {
		return err
	}
	deliveries := schedule.Deliveries{Deps: d}
	if due.UUID != nil && !b.enabled {
		return deliveries.Skip(ctx, *due.UUID)
	}
	if due.UUID != nil {
		if claimed, err := deliveries.Claim(ctx, *due.UUID, live.ID(ctx)); err != nil || !claimed {
			return err
		}
	}
	if b.model == "NodeWorkload" {
		return nodeDatabaseBackup(ctx, d, b, due)
	}
	r := &databaseRun{databaseSchedule: b, deadline: d.Now().Add(seconds(b.timeout)), trigger: due.trigger()}
	err = r.run(ctx)
	if ctx.Err() != nil {
		return ctx.Err() // The failed hook ends the executions of this run.
	}
	if err == nil && due.UUID != nil {
		if err := deliveries.Complete(ctx, *due.UUID, live.ID(ctx)); err != nil {
			return err
		}
	}
	if updateErr := r.update(ctx, apiwrite.M("finished_at", phptime.DateTime(d.Now()))); updateErr != nil {
		return updateErr
	}
	if r.team != nil {
		if err := event(ctx, d, "BackupCreated", *r.team); err != nil {
			return err
		}
	}
	return err
}

// trigger is a BackupTrigger. Only UpdateCoolify starts a backup before an update, and it runs in PHP.
func (o occurrence) trigger() string {
	if o.UUID != nil {
		return "scheduled"
	}
	return "manual"
}

type databaseRun struct {
	*databaseSchedule
	deadline time.Time
	trigger  string
	team     *int64
	source   *source
	server   *remote.Server
	engine   string

	container, directory string
	postgresUser         string
	postgresPassword     string
	mongo                account
	account              *account // The MySQL or MariaDB account that a service database accepts.

	// The state of the database that is backed up now.
	execution     int64
	executionUUID string
	location      string
	output        string
	size          int64
}

func (r *databaseRun) update(ctx context.Context, values *apiwrite.Map) error {
	if r.execution == 0 {
		return nil
	}
	return updateRow[models.ScheduledDatabaseBackupExecution](ctx, r.Deps, r.execution, values)
}

// left is the rest of the backup timeout, which limits the complete run.
func (r *databaseRun) left() (time.Duration, error) {
	left := r.deadline.Unix() - r.Now().Unix()
	if left < 1 {
		return 0, timeoutError(r.timeout)
	}
	return seconds(left), nil
}

// skipped logs a run without an execution, so that it does not look like a missed schedule.
func (r *databaseRun) skipped(reason string) {
	log.Printf("backups: database backup %s ended without a backup: %s", r.uuid, reason)
}

func (r *databaseRun) hide(ctx context.Context, text string) string {
	return r.redact(ctx, r.source, text, r.passwords()...)
}

// passwords are the ones that the commands of the dump can have.
func (r *databaseRun) passwords() []string {
	passwords := []string{r.postgresPassword, r.mongo.password}
	if r.account != nil {
		passwords = append(passwords, r.account.password)
	}
	return passwords
}

// databaseModels are the databases that Coolify can back up.
var databaseModels = []string{"StandalonePostgresql", "StandaloneMongodb", "StandaloneMysql", "StandaloneMariadb", "StandaloneClickhouse", "StandaloneInfluxdb", "StandaloneSqlite", "ServiceDatabase"}

// server is the one that runs the database, or nil when it is gone.
func (b *databaseSchedule) server(ctx context.Context, s *source) (*remote.Server, error) {
	if b.instance() {
		return loadServer(ctx, b.DB, 0) // coolify-db always runs on the Coolify host.
	}
	if s == nil || s.server == nil {
		return nil, nil
	}
	return loadServer(ctx, b.DB, *s.server)
}

func (r *databaseRun) run(ctx context.Context) error {
	team, err := findTeam(ctx, r.DB, r.databaseSchedule.team)
	if err != nil {
		return err
	}
	if team == nil {
		r.skipped("team_not_found")
		return deleteRow[models.ScheduledDatabaseBackup](ctx, r.Deps, r.id)
	}
	r.team = team
	if r.source, err = r.databaseSchedule.source(ctx); err != nil {
		return err
	}
	if r.source == nil {
		return errors.New(`Cannot assign null to property App\Jobs\DatabaseBackupJob::$database`)
	}
	if !slices.Contains(databaseModels, r.model) {
		return errors.New(`Cannot assign App\Models\` + r.model + ` to property App\Jobs\DatabaseBackupJob::$database of type App\Models\` + strings.Join(databaseModels, `|App\Models\`))
	}
	if r.server, err = r.databaseSchedule.server(ctx, r.source); err != nil {
		return err
	}
	if parent := r.source.parent; r.server == nil && (parent == nil || parent.network == nil && r.model != "ServiceDatabase") && !(r.model == "ServiceDatabase" && r.source.ofApplication()) {
		return errors.New(`Attempt to read property "server" on null`)
	}
	if r.server == nil {
		return errors.New(`Cannot assign null to property App\Jobs\DatabaseBackupJob::$server of type App\Models\Server`)
	}
	if err := r.failStale(ctx); err != nil {
		log.Printf("backups: cannot end the stale executions of backup %s", r.uuid)
	}
	if err := event(ctx, r.Deps, "BackupCreated", *team); err != nil {
		return err
	}
	if !strings.HasPrefix(r.source.Text("status"), "running") && r.databaseID != 0 {
		r.skipped("database_not_running")
		return nil
	}
	if reason, message, err := r.busy(ctx); err != nil || reason != "" {
		if err == nil {
			r.skipped(reason)
			err = r.recordSkipped(ctx, message)
		}
		return err
	}
	databases, err := r.prepare(ctx)
	if err != nil || len(databases) == 0 {
		return err
	}
	return r.backUp(ctx, databases)
}

// failStale is markStaleExecutionsAsFailed().
func (r *databaseRun) failStale(ctx context.Context) error {
	return r.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		stale, err := models.List[models.ScheduledDatabaseBackupExecution](u.Ctx, "created_at DESC", "scheduled_database_backup_id = $1 AND status = 'running' AND created_at < $2", r.id, phptime.DateTime(r.Now().Add(-2*seconds(r.timeout))))
		for _, execution := range stale {
			if err := models.Update(u.Ctx, execution, apiwrite.M("status", "failed", "message", "Marked as failed - backup execution exceeded maximum allowed time", "finished_at", phptime.DateTime(r.Now()))); err != nil {
				return err
			}
		}
		return err
	})
}

// busy finds an operation that could stop the dump or change the database during it.
func (r *databaseRun) busy(ctx context.Context) (reason, message string, err error) {
	if r.model == "ServiceDatabase" && r.source.ofApplication() {
		deploying, err := models.Exists[models.ApplicationDeploymentQueue](r.Write.Context(ctx), "application_id = $1 AND pull_request_id = 0 AND status IN ('queued', 'in_progress')", itoa(apiwrite.Int(r.source.Raw("application_id"))))
		if err != nil {
			return "", "", err
		}
		if deploying {
			return "application_deployment_in_progress", "Skipped: a deployment of the application was queued or in progress. A backup taken now could stop when the deployment recreates the database container.", nil
		}
	}
	running := false
	err = r.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if running, err = databaseops.Running(u, r.source.UUID()); err == nil && !running && r.model == "ServiceDatabase" && r.source.parent != nil {
			running, err = databaseops.LatestRunning(u, r.source.parent.uuid)
		}
		return err
	})
	if running {
		return "database_operation_in_progress", "Skipped: a start, restart or import of this database was in progress. A backup taken now could contain a partly restored database.", err
	}
	return "", "", err
}

func (r *databaseRun) create(ctx context.Context, values *apiwrite.Map) error {
	return r.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		execution, err := models.Create[models.ScheduledDatabaseBackupExecution](u.Ctx, values)
		if err == nil {
			r.execution = execution.ID
		}
		return err
	})
}

// recordSkipped shows a run without a backup in the execution list.
func (r *databaseRun) recordSkipped(ctx context.Context, message string) error {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return err
	}
	names := r.databases.String
	if r.dumpAll {
		names = "all"
	}
	var name any
	if phpvalue.Filled(names) {
		name = phpvalue.Shorten(names, 250)
	}
	return r.create(ctx, apiwrite.M("uuid", uuid, "database_name", name, "scheduled_database_backup_id", r.id, "status", "failed", "message", message, "filename", nil, "local_storage_deleted", false))
}

func (r *databaseRun) notify(ctx context.Context, class string, args handoff.Args) {
	args["backup"], args["database"], args["trigger"] = handoff.Model("ScheduledDatabaseBackup", r.id), handoff.Model(r.model, r.databaseID), r.trigger
	if err := notify(ctx, r.Deps, r.team, class, args); err != nil {
		log.Printf("backups: cannot send a notification for backup %s", r.uuid) // A notification never changes the state of a backup.
	}
}

// undetermined records a run that cannot start, because no database is known.
func (r *databaseRun) undetermined(ctx context.Context, variables string) error {
	message := "No database to back up: the container does not set " + variables + ". Select \"All databases\" or enter the databases to back up in the backup settings."
	if err := r.recordSkipped(ctx, message); err != nil {
		return err
	}
	r.skipped("no_databases_determined")
	r.notify(ctx, `Database\BackupFailed`, handoff.Args{"output": message, "database_name": "unknown"})
	return nil
}

func named(text string) sql.NullString { return sql.NullString{String: text, Valid: true} }

// prepare finds the container, its login and the databases to back up. It returns none when there is nothing to do.
func (r *databaseRun) prepare(ctx context.Context) ([]sql.NullString, error) {
	r.engine = r.databaseSchedule.engine(r.source)
	databases, dumpAll := r.databases, r.dumpAll && isSQL(r.source.kind)
	if r.model == "ServiceDatabase" {
		stable := r.source.Text("name") + "-" + r.source.parent.uuid
		if !containerName.MatchString(stable) {
			return nil, errors.New("Invalid database container name.")
		}
		r.directory, r.container = php.Slug(r.source.parent.name)+"-"+stable, stable
		if r.source.ofApplication() {
			var err error
			if r.container, err = r.applicationContainer(ctx); err != nil {
				return nil, err
			}
		}
		if r.dumpAll {
			databases = named("all")
		}
		found, done, err := r.login(ctx, databases)
		if err != nil || done {
			return nil, err
		}
		databases = found
	} else {
		r.container = r.source.UUID()
		r.directory = php.Slug(r.source.Text("name")) + "-" + r.container
		r.postgresUser = r.source.Text("postgres_user")
	}
	if !phpvalue.Filled(databases.String) {
		column := map[string]string{"postgres": "postgres_db", "mysql": "mysql_database", "mariadb": "mariadb_database", "clickhouse": "clickhouse_db", "influxdb": "influxdb_bucket", "sqlite": "sqlite_databases"}[r.engine]
		switch {
		case r.engine == "mongo", r.engine == "cassandra":
			databases = named("*")
		case column == "":
			r.skipped("unsupported_database_type")
			return nil, nil
		default:
			databases = sql.NullString{String: r.source.Text(column), Valid: r.source.Raw(column) != nil}
		}
		if r.engine != "sqlite" && !dumpAll {
			return r.inDirectory(ctx, []sql.NullString{databases})
		}
	}
	var list []sql.NullString
	switch {
	case dumpAll:
		list = append(list, named("all"))
	case r.engine != "":
		separator := ","
		if r.engine == "mongo" {
			separator = "|"
		}
		for name := range strings.SplitSeq(databases.String, separator) {
			list = append(list, named(phpvalue.Trim(name)))
		}
	default:
		r.skipped("no_databases_selected")
		return nil, nil
	}
	return r.inDirectory(ctx, list)
}

// inDirectory sets the backup directory.
func (r *databaseRun) inDirectory(ctx context.Context, databases []sql.NullString) ([]sql.NullString, error) {
	if r.instance() {
		r.container, r.directory = "coolify-db", backupstorage.Root+"/coolify/coolify-db-"+php.Slug(r.server.IP)
		if database.IsSQLite(config.Get().Database.URL) {
			r.engine, r.container = "coolify", "coolify"
		}
		return []sql.NullString{named("coolify")}, nil
	}
	team, err := teamName(ctx, r.Deps, *r.team)
	if err != nil {
		return nil, err
	}
	r.directory = fmt.Sprintf("%s/databases/%s-%d/%s", backupstorage.Root, php.Slug(team), *r.team, r.directory)
	return databases, nil
}

// containerName is ValidationPatterns::CONTAINER_NAME_PATTERN.
var containerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

// applicationContainer asks Docker for the container of a Compose application, whose name is generated.
func (r *databaseRun) applicationContainer(ctx context.Context) (string, error) {
	left, err := r.left()
	if err != nil {
		return "", err
	}
	service := r.source.Text("name")
	filters := []string{"label=coolify.pullRequestId=0", "label=com.docker.compose.service=" + service}
	commands := stopping.OwnerCommands("application", r.source.parent.uuid, filters, filters, "{{.Names}}")
	for i := range commands {
		commands[i] = strings.Replace(commands[i], "docker ps -a", "docker ps", 1)
	}
	out, err := r.Remote.Run(ctx, r.server, commands, remote.Opts{Timeout: left, DisableMultiplexing: true, MaxAttempts: 1})
	if backupstorage.Code(err) == backupstorage.TimeoutCode {
		err = timeoutError(r.timeout)
	}
	if err != nil {
		return "", err
	}
	var names []string
	for name := range strings.SplitSeq(out.Text, "\n") {
		if name = phpvalue.Trim(name); name != "" && name != "0" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "", errors.New("No running container of the Compose service " + service + " found on the server.")
	}
	if name := slices.Min(names); containerName.MatchString(name) {
		return name, nil
	}
	return "", errors.New("Invalid database container name.")
}

// variables are the lines of env in a container.
type variables []string

// first returns the value of the first line with the name.
func (v variables) first(name string) (string, bool) {
	for _, line := range v {
		if value, ok := strings.CutPrefix(line, name+"="); ok {
			return value, true
		}
	}
	return "", false
}

func (r *databaseRun) environment(ctx context.Context, filter string) (variables, error) {
	out, err := r.Remote.Run(ctx, r.server, []string{"docker exec " + remote.Quote(r.container) + " env" + filter}, remote.Opts{DisableMultiplexing: true})
	return strings.Split(out.Text, "\n"), err
}

// login reads the login of a service database from its container. The configured databases go before the one that the container names.
func (r *databaseRun) login(ctx context.Context, databases sql.NullString) (_ sql.NullString, done bool, err error) {
	configured := phpvalue.Filled(databases.String)
	switch r.engine {
	case "postgres":
		env, err := r.environment(ctx, " | grep -E '^(POSTGRES|PGUSER=)'")
		if err != nil {
			return databases, false, err
		}
		r.postgresUser = postgresUser(env)
		r.postgresPassword, _ = env.first("POSTGRES_PASSWORD")
		if name, ok := env.first("POSTGRES_DB"); !configured && ok {
			// PHP then looks for the database in a column that a service database does not have.
			databases = sql.NullString{String: name, Valid: phpvalue.Filled(name)}
		} else if !configured {
			databases = named(r.postgresUser)
		}
	case "mysql", "mariadb":
		filter, prefixes, client, names := " | grep MYSQL_", []string{"MYSQL"}, "mysql", "MYSQL_DATABASE"
		if r.engine == "mariadb" {
			filter, prefixes, client, names = "", []string{"MARIADB", "MYSQL"}, "mariadb", "MARIADB_DATABASE or MYSQL_DATABASE"
		}
		env, err := r.environment(ctx, filter)
		if err != nil {
			return databases, false, err
		}
		if err := r.findAccount(ctx, env, client, prefixes); err != nil {
			return databases, false, err
		}
		if configured {
			break
		}
		for _, prefix := range prefixes {
			if name, ok := env.first(prefix + "_DATABASE"); ok {
				return sql.NullString{String: name, Valid: phpvalue.Filled(name)}, false, nil
			}
		}
		return databases, true, r.undetermined(ctx, names)
	case "mongo":
		// Without the variables, the dump reports the missing login.
		if env, err := r.environment(ctx, " | grep MONGO_INITDB_"); err == nil {
			r.mongo.user, _ = env.first("MONGO_INITDB_ROOT_USERNAME")
			r.mongo.password, _ = env.first("MONGO_INITDB_ROOT_PASSWORD")
		}
		databases = named("*")
	case "cassandra":
	default:
		databases = sql.NullString{}
	}
	return databases, false, ctx.Err()
}

// postgresUser is PostgresUser::fromEnvLines().
func postgresUser(env variables) string {
	values := map[string]string{}
	for _, line := range env {
		name, value, _ := strings.Cut(phpvalue.Trim(line), "=")
		values[name] = value
	}
	for _, name := range []string{"POSTGRES_USER", "PGUSER", "POSTGRESQL_USERNAME"} {
		if values[name] != "" {
			return values[name]
		}
	}
	return "postgres"
}

// findAccount is resolveServiceMysqlAccount(): the first account that the container accepts, or the first one, so that the
// dump shows the error of the database.
func (r *databaseRun) findAccount(ctx context.Context, env variables, client string, prefixes []string) error {
	value := func(name string) string {
		for _, prefix := range prefixes {
			if value, _ := env.first(prefix + "_" + name); phpvalue.Filled(value) {
				return value
			}
		}
		return ""
	}
	var accounts []account
	for _, a := range []account{{"root", value("ROOT_PASSWORD")}, {"root", ""}, {value("USER"), value("PASSWORD")}} {
		if a.user != "" && !slices.Contains(accounts, a) {
			accounts = append(accounts, a)
		}
	}
	for _, a := range accounts {
		out, err := r.Remote.Run(ctx, r.server, []string{"docker exec " + remote.Quote(r.container) + " " + client + " " + a.login() + " -N -e 'SELECT 1' >/dev/null 2>&1 && echo ok"}, remote.Opts{IgnoreErrors: true, DisableMultiplexing: true})
		if err != nil {
			return err
		}
		if out.Text == "ok" {
			r.account = &a
			return nil
		}
	}
	r.account = &accounts[0]
	return nil
}

// newExecutionUUID starts with a prefix of this job, so that the failed hook finds the execution after a worker timeout.
func (r *databaseRun) newExecutionUUID(ctx context.Context) error {
	for range 3 {
		id, err := apiwrite.NewPublicID()
		if err != nil {
			return err
		}
		r.executionUUID = executionID(ctx, 16) + id[:8]
		exists, err := models.Exists[models.ScheduledDatabaseBackupExecution](r.Write.Context(ctx), "uuid=$1", r.executionUUID)
		if err != nil || !exists {
			return err
		}
	}
	return errors.New("Unable to generate unique UUID for backup execution after 3 attempts")
}

func (r *databaseRun) backUp(ctx context.Context, databases []sql.NullString) error {
	problem, succeeded := false, false
	for _, name := range databases {
		r.execution, r.location, r.output, r.size = 0, "", "", 0
		if err := r.newExecutionUUID(ctx); err != nil {
			return err
		}
		database, err := r.dumpToFile(ctx, name)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			problem = true
			if moved, err := r.failed(ctx, database, err); err != nil || moved {
				return err
			}
			continue
		}
		succeeded = true
		warned, err := r.store(ctx, database)
		if err != nil {
			return err
		}
		problem = problem || warned
	}
	if succeeded {
		if err := r.removeOld(ctx); err != nil {
			log.Printf("backups: the retention cleanup of backup %s failed", r.uuid)
		}
	}
	if problem {
		return ctx.Err()
	}
	return r.recovered(ctx)
}

// fileName returns the name of the backup file and the database_name of its execution.
func (r *databaseRun) fileName(database string) (file, name string) {
	suffix := "-" + itoa(r.Now().Unix()) + "-" + r.executionUUID
	switch r.engine {
	case "postgres", "mysql", "mariadb":
		program := map[string]string{"postgres": "pg-dump", "mysql": "mysql-dump", "mariadb": "mariadb-dump"}[r.engine]
		if r.dumpAll {
			return program + "-all" + suffix + ".gz", database
		}
		return program + "-" + backupstorage.SafeName(database) + suffix + ".dmp", database
	case "mongo":
		name, _, _ = strings.Cut(database, ":")
		return "mongo-dump-" + backupstorage.SafeName(name) + suffix + ".tar.gz", name
	case "clickhouse":
		return "clickhouse-backup" + suffix + ".zip", database
	case "sqlite":
		return "sqlite-backup-" + database + suffix + ".gz", database
	case "coolify":
		return "coolify-sqlite" + suffix + ".gz", database
	case "influxdb", "cassandra":
		return r.engine + "-backup" + suffix + ".tar.gz", database
	}
	return "", ""
}

// dumpToFile writes the local file of one database. It returns the name of the database for the notifications.
func (r *databaseRun) dumpToFile(ctx context.Context, name sql.NullString) (*string, error) {
	if !name.Valid {
		return nil, errors.New(`App\Jobs\DatabaseBackupJob::backupFilenamePart(): Argument #1 ($database) must be of type string, null given`)
	}
	database := name.String
	if r.engine == "mongo" && database == "*" {
		database = "all"
	}
	file, databaseName := r.fileName(database)
	if file == "" {
		return &database, errors.New("Unsupported database type")
	}
	r.location = r.directory + "/" + file
	if err := r.create(ctx, apiwrite.M("uuid", r.executionUUID, "database_name", databaseName, "filename", r.location, "scheduled_database_backup_id", r.id, "local_storage_deleted", false)); err != nil {
		return &database, err
	}
	if err := event(ctx, r.Deps, "BackupCreated", *r.team); err != nil {
		return &database, err
	}
	if err := r.dump(ctx, database); err != nil {
		return &database, err
	}
	out, err := r.Remote.Run(ctx, r.server, []string{"du -b " + remote.Quote(r.location) + " | cut -f1"}, remote.Opts{IgnoreErrors: true, DisableMultiplexing: true})
	if err != nil {
		return &database, err
	}
	if r.size = phpInt(out.Text); r.size <= 0 {
		err = errors.New("Local backup file is empty or was not created")
		if r.output != "" {
			err = errors.New(r.output)
		}
	}
	return &database, err
}

// phpInt is (int) of a string.
func phpInt(text string) int64 {
	n, _ := strconv.ParseInt(leadingDigits.FindString(strings.TrimLeft(text, " \t\n\r\v\f")), 10, 64)
	return n
}

var leadingDigits = regexp.MustCompile(`^[+-]?\d+`)

// failed records a failed dump. It reports true when another Horizon node runs the backup again.
func (r *databaseRun) failed(ctx context.Context, database *string, cause error) (moved bool, err error) {
	message := r.hide(ctx, cause.Error())
	var kept any // The name of a partial file that stays. The deletion of the execution or the schedule tries it again.
	if r.location != "" {
		if err := backupstorage.DeleteLocal(ctx, r.Deps, r.server, true, r.location); err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			kept = r.location
			message += "\n\nWarning: The partial backup file could not be deleted: " + r.hide(ctx, err.Error())
		}
	}
	if explained := r.explain(backupstorage.Code(cause)); explained != "" {
		message = explained + "\n\n" + message
	}
	if err := r.update(ctx, apiwrite.M("status", "failed", "message", message, "size", max(r.size, 0), "filename", kept, "s3_uploaded", nil, "finished_at", phptime.DateTime(r.Now()))); err != nil {
		return false, err
	}
	if movedToOtherNode(ctx, r.Deps, "database_backup", r.id) {
		return true, nil
	}
	args := handoff.Args{"output": message, "database_name": nil}
	if database != nil {
		args["database_name"] = *database
	}
	r.notify(ctx, `Database\BackupFailed`, args)
	return false, nil
}

// explain tells why a dump was stopped from outside. The dump tool cannot report this itself.
func (r *databaseRun) explain(code int) string {
	switch code {
	case backupstorage.TimeoutCode:
		return "The backup stopped with exit code 124: it did not finish within the backup timeout of " + itoa(r.timeout) + " seconds. " +
			"The timeout counts for the complete run: the dumps and S3 uploads of all databases. Increase the timeout in the backup settings."
	case 137:
		return "The backup stopped with exit code 137: the dump process or the database container was killed (SIGKILL). " +
			"This is usually the out-of-memory killer: the dump runs inside the database container and shares its memory limit. " +
			"Check the memory limit of the database and the kernel log (dmesg) on the server."
	case 143:
		return "The backup stopped with exit code 143: the dump process or the database container was terminated (SIGTERM), " +
			"for example because the database was stopped or restarted during the backup."
	case 255:
		return "The backup stopped with exit code 255: the SSH connection to the server closed. " +
			"Check the network connection and the SSH server log on the server."
	}
	return ""
}

// store uploads a finished dump and ends its execution. A failed upload keeps the local file and is only a warning.
func (r *databaseRun) store(ctx context.Context, database *string) (warned bool, err error) {
	var failure, warning string
	uploaded, localDeleted := false, false
	if r.saveS3 {
		failure, err = r.upload(ctx)
		if err == nil && failure == "" {
			uploaded = true
			if r.disableLocal {
				// The upload worked, so a file that stays is not an upload failure. Its execution keeps the file name, and
				// the retention deletes it later. PHP ignores the failed removal and records the file as deleted.
				if deleteErr := backupstorage.DeleteLocal(ctx, r.Deps, r.server, true, r.location); deleteErr != nil {
					warning = "Warning: Storage upload succeeded, but the local backup file could not be deleted: " + r.hide(ctx, deleteErr.Error())
				} else {
					localDeleted = true
				}
			}
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil {
			failure = r.hide(ctx, err.Error())
		}
	}
	var message any
	text := ""
	if r.output != "" {
		text = r.hide(ctx, r.output)
		message = text
	}
	if failure != "" {
		warning = "Warning: Storage upload failed: " + failure
	}
	if warning != "" {
		if text != "" && text != "0" {
			warning = text + "\n\n" + warning
		}
		message = warning
	}
	values := apiwrite.M("status", "success", "message", message, "size", r.size, "s3_uploaded", nil, "local_storage_deleted", localDeleted, "finished_at", phptime.DateTime(r.Now()))
	if r.saveS3 {
		values.Set("s3_uploaded", uploaded)
	}
	if err := r.update(ctx, values); err != nil {
		return false, err
	}
	args := handoff.Args{"database_name": *database}
	if failure != "" {
		args["s3_error"] = failure
		r.notify(ctx, `Database\BackupSuccessWithS3Warning`, args)
		return true, nil
	}
	r.notify(ctx, `Database\BackupSuccess`, args)
	return false, nil
}

// upload is uploadToS3Destinations(): it records one copy for each storage and returns the errors of the failed ones.
func (r *databaseRun) upload(ctx context.Context) (string, error) {
	storages, err := backupstorage.Database.Selected(ctx, r.Deps, r.id)
	if err != nil {
		return "", err
	}
	if len(storages) == 0 {
		previous := "null"
		if r.storage.Valid {
			previous = itoa(r.storage.Int64)
		}
		if err := updateRow[models.ScheduledDatabaseBackup](ctx, r.Deps, r.id, apiwrite.M("save_s3", false, "s3_storage_id", nil)); err != nil {
			return "", err
		}
		r.saveS3 = false
		return "", errors.New("Backup storage configuration is missing or has been deleted (storage ID: " + previous + "). Uploads to a backup storage are disabled for this schedule.")
	}
	var failures []string
	for _, storage := range storages {
		var message any
		uploadErr := r.uploadTo(ctx, storage)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if uploadErr != nil {
			text := r.hide(ctx, uploadErr.Error())
			message = text
			failures = append(failures, storage.Name+": "+text)
		}
		if err := r.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			_, err := models.Create[models.DatabaseBackupS3Replica](u.Ctx, apiwrite.M("execution_id", r.execution, "s3_storage_id", storage.ID, "s3_uploaded", uploadErr == nil, "message", message))
			return err
		}); err != nil {
			failures = append(failures, storage.Name+": "+r.hide(ctx, err.Error()))
		}
	}
	if err := backupstorage.Database.RefreshSummary(ctx, r.Deps, r.execution); err != nil {
		return "", err
	}
	return strings.Join(failures, "\n"), nil
}

func (r *databaseRun) uploadTo(ctx context.Context, storage *backupstorage.Storage) error {
	helper := "backup-of-" + r.executionUUID
	err := func() error {
		if err := storage.Test(ctx, r.Deps); err != nil {
			return err
		}
		if r.source.parent == nil || r.source.parent.network == nil {
			return errors.New(`Attempt to read property "network" on null`)
		}
		if !storage.IsS3() {
			return r.uploadWithRclone(ctx, storage, helper)
		}
		image, err := dockerconf.HelperImage(ctx, r.DB, r.Instance.Root)
		if err != nil {
			return err
		}
		left, err := r.left()
		if err != nil {
			return err
		}
		// A leftover helper would stop a repeated batch with a name conflict.
		if _, err := r.Remote.Run(ctx, r.server, []string{
			"docker rm -f " + helper + " >/dev/null 2>&1 || true",
			"docker run -d --network " + remote.Quote(*r.source.parent.network) + " --name " + helper + " --rm " + storage.EnvOptions() + " " +
				backupstorage.FileMount(dockerconf.DevHostPath(r.server.IP, r.location), r.location) + " " + image,
		}, remote.Opts{Timeout: left, DisableMultiplexing: true}); err != nil {
			return err
		}
		transfer := &backupstorage.Transfer{Deps: r.Deps, Storage: storage, Server: r.server, Container: helper, Image: image, Network: *r.source.parent.network}
		return transfer.UploadFile(ctx, r.location, r.size, helper, r.left)
	}()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if backupstorage.Code(err) == backupstorage.TimeoutCode {
		err = timeoutError(r.timeout)
	}
	if _, removeErr := r.Remote.Run(ctx, r.server, []string{stopping.RemoveCommand(helper)}, remote.Opts{DisableMultiplexing: true}); removeErr != nil {
		return removeErr
	}
	return err
}

func (r *databaseRun) uploadWithRclone(ctx context.Context, storage *backupstorage.Storage, container string) error {
	rclone := backupstorage.Rclone{Transfer: &backupstorage.Transfer{Deps: r.Deps, Storage: storage, Server: r.server, Container: container, Network: *r.source.parent.network}}
	left, err := r.left()
	if err != nil {
		return err
	}
	if err := rclone.Start(ctx, [][2]string{{dockerconf.DevHostPath(r.server.IP, r.location), r.location}}, left); err != nil {
		return err
	}
	if left, err = r.left(); err != nil {
		return err
	}
	return rclone.Upload(ctx, r.location, left)
}

// recovered tells the team once that a backup that failed before works again.
func (r *databaseRun) recovered(ctx context.Context) error {
	failing, warned, err := releaseBoth(ctx, r.DB, throttle.Subject{Model: "ScheduledDatabaseBackup", ID: r.id}, databaseBackupFailed, databaseBackupWarning)
	if err != nil || !failing && !warned {
		return err
	}
	name := r.source.Text("name")
	link := r.source.parent.link()
	if r.instance() {
		link = notices.AppURL() + "/settings/backup"
	}
	address, err := recoveredURL(ctx, r.Deps, link)
	if err == nil {
		err = notify(ctx, r.Deps, r.team, "ScheduledJobRecovered", handoff.Args{
			"failureEvent": "backup_failure", "title": "Database backup for " + name + " works again.", "webhookEvent": "backup_recovered", "url": address,
			"webhookData": map[string]string{"database_name": name, "database_uuid": r.source.UUID(), "backup_uuid": r.uuid}, "resource": handoff.Model(r.model, r.databaseID),
		})
	}
	if err != nil {
		log.Printf("backups: cannot send the recovery of backup %s", r.uuid)
	}
	return nil
}

func releaseBoth(ctx context.Context, db *sql.DB, subject throttle.Subject, failure, warning string) (failing, warned bool, err error) {
	if failing, err = throttle.Release(ctx, db, subject, failure); err == nil {
		warned, err = throttle.Release(ctx, db, subject, warning)
	}
	return failing, warned, err
}

// databaseBackupJobFailed is failed(). handle() already reported each finished execution.
func databaseBackupJobFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	b, due, err := databaseJob(ctx, d, raw)
	if errors.Is(err, live.ErrMissingModel) {
		return nil
	}
	if err != nil {
		return err
	}
	if due.UUID != nil {
		if err := (schedule.Deliveries{Deps: d}).Fail(ctx, *due.UUID, live.ID(ctx)); err != nil {
			return err
		}
	}
	if b.model == "NodeWorkload" {
		return nodeDatabaseBackupFailed(ctx, d, b, due, cause)
	}
	source, err := b.source(ctx)
	if err != nil {
		return err
	}
	message := reason(cause)
	var names, partial []string
	var unfinished []*models.ScheduledDatabaseBackupExecution // Those of the partial files.
	count := 0
	text := b.redact(ctx, source, fmt.Sprintf("Job permanently failed after %d attempts: %s", live.Attempt(ctx), message))
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		executions, err := models.List[models.ScheduledDatabaseBackupExecution](u.Ctx, "id", "scheduled_database_backup_id = $1 AND uuid LIKE $2", b.id, executionID(ctx, 16)+"%")
		count = len(executions)
		for _, execution := range executions {
			file := phpvalue.OrEmpty(execution.Filename)
			if execution.Status == "failed" && file != "" {
				// The start of Coolify ended the execution of the stopped worker, but it does not delete the file.
				partial, unfinished = append(partial, file), append(unfinished, execution)
			}
			if execution.Status == "success" || execution.Status == "failed" {
				continue
			}
			name := "unknown"
			if execution.DatabaseName != nil {
				name = *execution.DatabaseName
			}
			names = append(names, name)
			if file != "" {
				partial, unfinished = append(partial, file), append(unfinished, execution)
			}
			if err := models.Update(u.Ctx, execution, apiwrite.M("status", "failed", "message", text, "size", int64(0), "finished_at", phptime.DateTime(d.Now()))); err != nil {
				return err
			}
		}
		return err
	}); err != nil {
		return err
	}
	// Retention never sees the partial files. An execution whose file stays keeps the name, so the deletion of the execution
	// or the schedule tries it again.
	if len(partial) > 0 {
		if server, err := b.server(ctx, source); err != nil || server != nil && backupstorage.DeleteLocal(ctx, d, server, true, partial...) != nil {
			log.Printf("backups: cannot delete the partial file of backup %s", b.uuid)
			unfinished = nil
		}
	}
	for _, execution := range unfinished {
		if err := models.Update(d.Write.Context(ctx), execution, apiwrite.M("filename", nil)); err != nil {
			return err
		}
	}
	if count > 0 && len(names) == 0 {
		return nil
	}
	team, err := findTeam(ctx, d.DB, b.team)
	if err != nil {
		return err
	}
	if source == nil {
		log.Printf("backups: backup %s failed and its database is gone", b.uuid)
		return nil // PHP cannot build the notification without the database.
	}
	if len(names) == 0 {
		names = []string{"unknown"}
	}
	output := b.redact(ctx, source, message)
	r := &databaseRun{databaseSchedule: b, team: team, trigger: due.trigger()}
	for _, name := range names {
		r.notify(ctx, `Database\BackupFailed`, handoff.Args{"output": output, "database_name": name})
	}
	return nil
}
