package backups

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/config"
	"app/internal/dockerconf"
	"app/internal/phpvalue"
	"app/internal/remote"
)

// dump writes one database into the backup file.
func (r *databaseRun) dump(ctx context.Context, database string) error {
	directory := backupstorage.DirectoryCommands(r.server, r.directory)
	archive := path.Base(r.location)
	switch r.engine {
	case "postgres":
		return r.dumpPostgres(ctx, directory, database)
	case "mongo":
		return r.dumpMongo(ctx, directory, database)
	case "mysql":
		return r.dumpMySQL(ctx, directory, database, "mysqldump", r.source.Text("mysql_root_password"))
	case "mariadb":
		return r.dumpMySQL(ctx, directory, database, "mariadb-dump", r.source.Text("mariadb_root_password"))
	case "clickhouse":
		commands, err := r.clickhouseCommands(database, archive)
		return r.dumpInContainer(ctx, directory, commands, err, "docker exec "+remote.Quote(r.container)+" rm -f "+remote.Quote(clickhouseBackups+archive))
	case "influxdb":
		commands, err := r.influxCommands(database, archive)
		return r.dumpInContainer(ctx, directory, commands, err, r.influxCleanup(archive))
	case "cassandra":
		commands, err := r.cassandraCommands(database, archive)
		return r.dumpInContainer(ctx, directory, commands, err, r.cassandraCleanup(archive))
	case "coolify": // The SQLite file of this instance.
		if config.Get().Local() {
			return r.uploadDump(ctx, directory)
		}
		return r.write(ctx, append(directory, "docker exec "+remote.Quote(r.container)+" coolify db:dump > "+remote.Quote(r.location)))
	case "sqlite":
		if !sqliteNames.MatchString(database) {
			return errors.New("Invalid database file name: " + database)
		}
		script := `f=$(mktemp) && sqlite3 -readonly ` + remote.Quote("/var/lib/sqlite/"+database) + ` '.timeout 10000' "VACUUM INTO '$f'" && cat "$f"; s=$?; rm -f "$f"; exit $s`
		compressed, err := r.compressed(ctx, "docker exec "+remote.Quote(r.container)+" sh -c "+remote.Quote(script))
		if err != nil {
			return err
		}
		return r.write(ctx, append(directory, compressed))
	}
	return errors.New("Unsupported database type")
}

// uploadDump is for development, where the localhost server is a virtual machine without the Coolify container: it makes
// the copy here and sends it to the server.
func (r *databaseRun) uploadDump(ctx context.Context, directory []string) error {
	file, err := os.CreateTemp("", "coolify-dump-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	dump := exec.CommandContext(ctx, "coolify", "db:dump")
	dump.Stdout = file
	if err := dump.Run(); err != nil {
		return fmt.Errorf("coolify db:dump failed: %w", err)
	}
	uploaded := "/tmp/" + filepath.Base(file.Name())
	if _, err := r.Remote.Upload(ctx, r.server, file.Name(), uploaded, remote.Opts{}); err != nil {
		return err
	}
	return r.write(ctx, append(directory, "mv "+remote.Quote(uploaded)+" "+remote.Quote(r.location)))
}

// sqliteNames is StandaloneSqlite::DATABASES_PATTERN.
var sqliteNames = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(,[A-Za-z0-9][A-Za-z0-9._-]*)*\n?$`)

// dumpInContainer runs a dump that leaves files in the container, and always removes them.
func (r *databaseRun) dumpInContainer(ctx context.Context, directory, commands []string, invalid error, cleanup string) error {
	err := invalid
	if err == nil {
		err = r.write(ctx, append(directory, commands...))
	}
	// A cleanup error does not replace the error of the backup.
	r.Remote.Run(ctx, r.server, []string{cleanup}, remote.Opts{IgnoreErrors: true, Timeout: cleanupTimeout, DisableMultiplexing: true, MaxAttempts: 1})
	return err
}

// write runs the commands that create the backup file. They run only once, because a dump that lost its SSH connection
// can still write into the file.
func (r *databaseRun) write(ctx context.Context, commands []string) error {
	// The dump and its redirect must run in one root shell when the SSH user is not root.
	redirect := "> " + remote.Quote(r.location)
	for i, command := range commands {
		if strings.Contains(command, redirect) {
			commands[i] = "sh -c " + remote.Quote(command)
		}
	}
	left, err := r.left()
	if err != nil {
		return err
	}
	out, err := r.Remote.Run(ctx, r.server, commands, remote.Opts{Timeout: left, DisableMultiplexing: true, MaxAttempts: 1})
	if backupstorage.Code(err) == backupstorage.TimeoutCode {
		return timeoutError(r.timeout)
	}
	if err != nil {
		return err
	}
	r.output = out.Text
	return nil
}

// compressed pipes a dump through the compressor of the helper image. It fails when one of the two commands fails.
func (r *databaseRun) compressed(ctx context.Context, dump string) (string, error) {
	compressor, err := compressorOf(ctx, r.Deps, r.server.ID)
	if err != nil {
		return "", err
	}
	image, err := dockerconf.HelperImage(ctx, r.DB, r.Instance.Root)
	if err != nil {
		return "", err
	}
	return `status=$( { { ` + dump + `; echo $? >&3; } | docker run --rm -i ` + remote.Quote(image) + " sh -c " + remote.Quote("compressor=$("+compressor+"); exec $compressor") +
		" > " + remote.Quote(r.location) + `; } 3>&1 ) && [ "$status" -eq 0 ]`, nil
}

var supabaseImage = regexp.MustCompile(`(^|/)supabase/postgres(:|@|\n?$)`)

func (r *databaseRun) dumpPostgres(ctx context.Context, commands []string, database string) error {
	command := "docker exec"
	if r.postgresPassword != "" && r.postgresPassword != "0" {
		command += " -e PGPASSWORD=" + remote.Quote(r.postgresPassword)
	}
	if supabaseImage.MatchString(r.source.Text("image")) {
		command += " -e PGHOST='127.0.0.1'"
	}
	user, container := remote.Quote(r.postgresUser), remote.Quote(r.container)
	if r.dumpAll {
		var err error
		if command, err = r.compressed(ctx, command+" "+container+" pg_dumpall --username "+user); err != nil {
			return err
		}
	} else {
		if err := dockerconf.ShellSafePath(database, "database name"); err != nil {
			return err
		}
		command += " " + container + " pg_dump --format=custom --username " + user + " " + remote.Quote(database) + " > " + remote.Quote(r.location)
	}
	return r.write(ctx, append(commands, command))
}

func (r *databaseRun) dumpMySQL(ctx context.Context, commands []string, database, program, rootPassword string) error {
	account := account{"root", rootPassword}
	if r.account != nil {
		account = *r.account
	}
	login := account.login()
	if account.user != "root" {
		login += " --no-tablespaces" // An application user does not have the PROCESS privilege.
	}
	command := "docker exec " + remote.Quote(r.container) + " " + program + " " + login
	if r.dumpAll {
		var err error
		if command, err = r.compressed(ctx, command+" --all-databases --single-transaction --quick --lock-tables=false"); err != nil {
			return err
		}
	} else {
		if err := dockerconf.ShellSafePath(database, "database name"); err != nil {
			return err
		}
		command += " " + remote.Quote(database) + " > " + remote.Quote(r.location)
	}
	return r.write(ctx, append(commands, command))
}

// account is a MySQL or MariaDB login.
type account struct{ user, password string }

func (a account) login() string {
	login := "-u root"
	if a.user != "root" {
		login = "-u " + remote.Quote(a.user)
	}
	if phpvalue.Filled(a.password) {
		login += " -p" + remote.Quote(a.password)
	}
	return login
}

func (r *databaseRun) mongoURL() (string, error) {
	if r.model == "StandaloneMongodb" {
		address := "mongodb://" + phpvalue.RawURLEncode(r.source.Text("mongo_initdb_root_username")) + ":" + phpvalue.RawURLEncode(r.source.Text("mongo_initdb_root_password")) + "@" + r.source.UUID() + ":27017/?directConnection=true"
		if apiwrite.Bool(r.source.Raw("enable_ssl")) {
			address += "&tls=true&tlsCAFile=/etc/mongo/certs/ca.pem"
			if r.source.Text("ssl_mode") == "verify-full" {
				address += "&tlsCertificateKeyFile=/etc/mongo/certs/server.pem"
			}
		}
		return address, nil
	}
	if !phpvalue.Filled(r.mongo.user) || !phpvalue.Filled(r.mongo.password) {
		return "", errors.New("MongoDB credentials not found. Ensure MONGO_INITDB_ROOT_USERNAME and MONGO_INITDB_ROOT_PASSWORD environment variables are available in the container.")
	}
	return "mongodb://" + phpvalue.RawURLEncode(r.mongo.user) + ":" + phpvalue.RawURLEncode(r.mongo.password) + "@" + r.container + ":27017", nil
}

func (r *databaseRun) dumpMongo(ctx context.Context, commands []string, databaseWithCollections string) error {
	address, err := r.mongoURL()
	if err != nil {
		return err
	}
	old := strings.HasPrefix(r.source.Text("image"), "mongo:4")
	command := "docker exec " + remote.Quote(r.container) + " mongodump"
	if !old {
		command += " --authenticationDatabase=admin"
	}
	command += " --uri=" + remote.Quote(address)
	if databaseWithCollections != "all" {
		name, collections, excludes := strings.Cut(databaseWithCollections, ":")
		if err := dockerconf.ShellSafePath(name, "database name"); err != nil {
			return err
		}
		if !old {
			command += " --db " + remote.Quote(name)
		}
		command += " --gzip"
		if excludes {
			for collection := range strings.SplitSeq(collections, ",") {
				collection = phpvalue.Trim(collection)
				if err := dockerconf.ShellSafePath(collection, "collection name"); err != nil {
					return err
				}
				command += " --excludeCollection " + remote.Quote(collection)
			}
		}
	} else {
		command += " --gzip"
	}
	return r.write(ctx, append(commands, command+" --archive > "+remote.Quote(r.location)))
}

const (
	clickhouseBackups = "/var/lib/clickhouse/backups/"
	influxBackups     = "/tmp/coolify-influxdb-backup"
	cassandraBackups  = "/tmp/coolify-cassandra-backup"
)

func (r *databaseRun) clickhouseCommands(database, archive string) ([]string, error) {
	if err := dockerconf.ShellSafePath(database, "database name"); err != nil {
		return nil, err
	}
	return []string{
		"mkdir -p " + remote.Quote(r.directory),
		"docker exec " + remote.Quote(r.container) + " clickhouse-client --query " + remote.Quote(fmt.Sprintf("BACKUP DATABASE `%s` TO File('%s')", database, archive)),
		"docker cp " + remote.Quote(r.container+":"+clickhouseBackups+archive) + " " + remote.Quote(r.location),
	}, nil
}

func (r *databaseRun) influxCommands(bucket, archive string) ([]string, error) {
	if err := dockerconf.ShellSafePath(bucket, "bucket name"); err != nil {
		return nil, err
	}
	exec, name := "docker exec "+remote.Quote(r.container), strings.TrimSuffix(archive, ".tar.gz")
	return []string{
		"mkdir -p " + remote.Quote(r.directory),
		r.influxCleanup(archive),
		exec + " mkdir -p " + remote.Quote(influxBackups),
		exec + " sh -c " + remote.Quote(`influx backup "$1" --host http://127.0.0.1:8086 --bucket "$2" --token "$DOCKER_INFLUXDB_INIT_ADMIN_TOKEN"`) + " sh " + remote.Quote(influxBackups+"/"+name) + " " + remote.Quote(bucket),
		exec + " tar -czf " + remote.Quote(influxBackups+"/"+archive) + " -C " + remote.Quote(influxBackups) + " " + remote.Quote(name),
		"docker cp " + remote.Quote(r.container+":"+influxBackups+"/"+archive) + " " + remote.Quote(r.location),
	}, nil
}

func (r *databaseRun) influxCleanup(archive string) string {
	return "docker exec " + remote.Quote(r.container) + " rm -rf " + remote.Quote(influxBackups+"/"+strings.TrimSuffix(archive, ".tar.gz")) + " " + remote.Quote(influxBackups+"/"+archive)
}

// cassandraSnapshot is CassandraBackupCommand::SNAPSHOT_SCRIPT. It has no line break, | or $(, because the sudo parser changes them.
const cassandraSnapshot = `set -eu; work="$1"; tag="$2"; shift 2; ` +
	`mkdir -p "$work/data"; ` +
	`cq() { cqlsh -u "$CASSANDRA_USER" -p "$CASSANDRA_PASSWORD" "$@"; }; ` +
	`dump() { if [ "$#" -eq 0 ]; then cq -e "DESC SCHEMA"; else for ks in "$@"; do cq -e "DESC KEYSPACE \"$ks\""; done; fi; }; ` +
	`dump "$@" > "$work/schema.cql"; ` +
	`if [ "$#" -eq 0 ]; then nodetool snapshot -t "$tag"; else nodetool snapshot -t "$tag" -- "$@"; fi; ` +
	`dump "$@" > "$work/schema.after.cql"; ` +
	`if ! cmp -s "$work/schema.cql" "$work/schema.after.cql"; then echo "The schema changed while the snapshot was taken. Nothing was backed up. The next backup takes a new snapshot." >&2; exit 1; fi; ` +
	`rm -f "$work/schema.after.cql"; ` +
	`for snap in /var/lib/cassandra/data/*/*/snapshots/"$tag"; do if [ -d "$snap" ]; then ` +
	`table_dir="${snap%/snapshots/*}"; table="${table_dir##*/}"; ks_dir="${table_dir%/*}"; ks="${ks_dir##*/}"; ` +
	`case "$ks" in system|system_schema|system_auth|system_distributed|system_traces|system_views|system_virtual_schema|system_cluster_metadata|system_accord|system_accord_debug) ;; *) mkdir -p "$work/data/$ks"; ln -s "$snap" "$work/data/$ks/${table%-*}";; esac; ` +
	`fi; done`

var keyspaceName = regexp.MustCompile(`^[A-Za-z0-9_]{1,48}\n?$`)

func (r *databaseRun) cassandraCommands(keyspace, archive string) ([]string, error) {
	exec, name, arguments := "docker exec "+remote.Quote(r.container), strings.TrimSuffix(archive, ".tar.gz"), ""
	if keyspace != "*" {
		if !keyspaceName.MatchString(keyspace) {
			return nil, errors.New("Invalid Cassandra keyspace name: " + keyspace)
		}
		arguments = " " + remote.Quote(keyspace)
	}
	return []string{
		"mkdir -p " + remote.Quote(r.directory),
		r.cassandraCleanup(archive),
		exec + " bash -c " + remote.Quote(cassandraSnapshot) + " bash " + remote.Quote(cassandraBackups+"/"+name) + " " + remote.Quote(name) + arguments,
		exec + " tar -czhf " + remote.Quote(cassandraBackups+"/"+archive) + " -C " + remote.Quote(cassandraBackups) + " " + remote.Quote(name),
		"docker cp " + remote.Quote(r.container+":"+cassandraBackups+"/"+archive) + " " + remote.Quote(r.location),
	}, nil
}

func (r *databaseRun) cassandraCleanup(archive string) string {
	name := strings.TrimSuffix(archive, ".tar.gz")
	return "docker exec " + remote.Quote(r.container) + " sh -c " + remote.Quote(`rm -rf "$1" "$2"; nodetool clearsnapshot -t "$3" > /dev/null 2>&1; true`) + " sh " +
		remote.Quote(cassandraBackups+"/"+name) + " " + remote.Quote(cassandraBackups+"/"+archive) + " " + remote.Quote(name)
}
