package databaseimport

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/config"
	"app/internal/databaseops"
	"app/internal/dockerconf"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/storageprobe"
)

const (
	maxBytes   = 10 << 30
	freeBytes  = 1 << 30 // Must stay free on the server after the copies of an import.
	gibibyte   = 1 << 30
	lockTime   = 1800 * time.Second
	helperFile = "/tmp/restore"

	alreadyRunning = "A database import is already running."
	ownBackupsOnly = "You can import only backups of this database. Importing other files needs write access on the whole team."
	needsDeploy    = "Missing required permissions: deploy. An import runs the dump in the database container, so it needs a token with the deploy permission."
)

// Target is the database that gets the backup.
type Target struct {
	Database  *apiwrite.Record
	Type      string // The name of the engine is in it.
	Kind      string // "standalone_database" or "service_database".
	Image     string
	Server    *remote.Server
	Swarm     bool
	Container string
	Network   string
	// BackupName is the end of the folder name of its backups.
	BackupName string
	// SQLiteFiles are the files of a standalone SQLite database.
	SQLiteFiles []string
}

type source struct {
	postgresDatabase                                        string
	createDatabase                                          bool
	kind, uploadID, path, storage                           string
	sqliteFile                                              *string
	dumpAll, replaceExisting, keepOwners, restoreMySQLUsers bool
	anyFile                                                 bool // The user can also import files that are no backup of the database.
}

func fail(message string) error { return apiwrite.FailMessage(http.StatusUnprocessableEntity, message) }

func parse(c *apiwrite.Call) (source, error) {
	in := c.JSONFields()
	fields := []apiwrite.FieldRules{
		apiwrite.F("source", "required|in:upload,s3,server"),
		apiwrite.F("upload_id", "required_if:source,upload|prohibited_unless:source,upload|uuid"),
		apiwrite.F("s3_storage_uuid", "required_if:source,s3|prohibited_unless:source,s3|string"),
		apiwrite.F("path", "required_if:source,s3,server|prohibited_if:source,upload|string|max:4096"),
		apiwrite.F("dump_all", "sometimes|boolean"),
		apiwrite.F("replace_existing", "sometimes|boolean"),
		apiwrite.F("keep_owners", "sometimes|boolean"),
		apiwrite.F("postgres_database", "sometimes|string|max:63"), apiwrite.F("create_database", "sometimes|boolean"),
		apiwrite.F("restore_mysql_users", "sometimes|boolean"),
		apiwrite.F("sqlite_database", "sometimes|string|max:255"),
	}
	errs := in.Validate(nil, fields...).Extra(in, "source", "upload_id", "s3_storage_uuid", "path", "dump_all", "replace_existing", "keep_owners", "restore_mysql_users", "sqlite_database", "postgres_database", "create_database")
	if errs.Any() {
		return source{}, apiwrite.Invalid(errs)
	}
	if !c.P.HasAbility("deploy") {
		return source{}, apiwrite.FailMessage(http.StatusForbidden, needsDeploy)
	}
	s := source{postgresDatabase: in.Text("postgres_database"), createDatabase: apiwrite.Bool(in.Get("create_database")), kind: in.Text("source"), uploadID: in.Text("upload_id"), path: in.Text("path"), storage: in.Text("s3_storage_uuid"),
		dumpAll: apiwrite.Bool(in.Get("dump_all")), replaceExisting: apiwrite.Bool(in.Get("replace_existing")),
		keepOwners: apiwrite.Bool(in.Get("keep_owners")), restoreMySQLUsers: apiwrite.Bool(in.Get("restore_mysql_users")), anyFile: c.P.Allows("write", "", "", "")}
	if in.Get("postgres_database") != nil && !validPostgresName(s.postgresDatabase) {
		return source{}, fail("The PostgreSQL database name is invalid.")
	}
	if in.Get("sqlite_database") != nil {
		file := in.Text("sqlite_database")
		s.sqliteFile = &file
	}
	return s, nil
}

// sqliteTarget is the file that the backup replaces: the selected one, else the one in the name of the backup, else the first one.
func (t Target) sqliteTarget(s source) (string, error) {
	var file string
	switch {
	case s.sqliteFile != nil:
		file = *s.sqliteFile
	case len(t.SQLiteFiles) > 0:
		file = t.SQLiteFiles[0]
		name, longest := path.Base(s.path), 0
		for _, own := range t.SQLiteFiles {
			if len(own) > longest && (name == own || strings.HasPrefix(name, own+".") || strings.HasPrefix(name, "sqlite-backup-"+own+"-")) {
				file, longest = own, len(own)
			}
		}
	}
	if !slices.Contains(t.SQLiteFiles, file) {
		return "", fail("The SQLite database file is not one of the files of this database.")
	}
	return file, nil
}

// Start answers a request for an import. The caller found the database and checked that the user can update it.
// auditText is the value of an optional option in the audit log.
func auditText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// statusURL gets the ID of the import appended.
func Start(c *apiwrite.Call, t Target, statusURL string) (*apiwrite.Response, error) {
	s, err := parse(c)
	if err != nil {
		return nil, err
	}
	id, err := begin(c, t, s)
	if err != nil {
		return nil, err
	}
	err = c.Audit("api.database.import_started", apiwrite.M("team_id", c.P.TeamID, "database_uuid", t.Database.UUID(), "database_name", t.Database.Get("name"),
		"source", s.kind, "replace_existing", s.replaceExisting, "keep_owners", s.keepOwners, "restore_mysql_users", s.restoreMySQLUsers, "postgres_database", auditText(s.postgresDatabase), "create_database", s.createDatabase, "activity_id", id))
	if err != nil {
		return nil, err
	}
	statusURL += strconv.FormatInt(id, 10)
	return &apiwrite.Response{Status: http.StatusAccepted, Header: http.Header{"Location": {statusURL}},
		Body: apiwrite.M("id", id, "status", activity.Queued, "message", "Database import queued.", "status_url", statusURL)}, nil
}

var postgresName = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.-]{0,62}$")

func validPostgresName(name string) bool {
	return name != "template0" && name != "template1" && postgresName.MatchString(name)
}

func (s source) checkTarget(kind string) error {
	if s.postgresDatabase == "" {
		if s.createDatabase {
			return fail("Select the PostgreSQL database to create.")
		}
		return nil
	}
	if kind != "postgresql" || s.dumpAll {
		return fail("Only a PostgreSQL backup of one database can be restored into a selected database.")
	}
	if !validPostgresName(s.postgresDatabase) {
		return fail("The PostgreSQL database name is invalid.")
	}
	return nil
}

// begin checks the database, prepares the backup and starts the restore. It commits before it runs a command.
func begin(c *apiwrite.Call, t Target, s source) (id int64, err error) {
	kind := kindOf(t.Type)
	if kind == "" {
		return 0, fail("Database imports are not supported for this database type.")
	}
	if !strings.HasPrefix(t.Database.Text("status"), "running") {
		return 0, fail("The database must be running before an import can start.")
	}
	if err := s.checkTarget(kind); err != nil {
		return 0, err
	}
	sqliteFile := ""
	if t.Kind == "standalone_database" && kind == "sqlite" {
		if sqliteFile, err = t.sqliteTarget(s); err != nil {
			return 0, err
		}
	}
	if t.Swarm {
		return 0, apiwrite.FailMessage(http.StatusNotImplemented, "Database imports are not supported for Swarm servers yet.")
	}
	if !apiwrite.PatternOf("CONTAINER_NAME_PATTERN").Match(t.Container) {
		return 0, apiwrite.FailMessage(http.StatusBadRequest, "The database server or container is invalid.")
	}
	c.SlowReply(lockTime)
	return (&run{Call: c, Target: t, source: s, kind: kind, sqliteFile: sqliteFile, id: phpvalue.UUID()}).start()
}

// run is one import before its commands start.
type run struct {
	*apiwrite.Call
	Target
	source
	kind, sqliteFile, id string
	image                string // Of the helper container. See startHelper.
	cleanup              *apiwrite.Map
	discardUpload        func() // Deletes the staged upload. start calls it after the import started.
}

func importLock(database string) string { return "database-import:" + database }

func (i *run) backup() string { return "/tmp/restore_" + i.id }

func (i *run) start() (id int64, err error) {
	uuid := i.Database.UUID()
	cache, err := i.Cache()
	if err != nil {
		return 0, err
	}
	if err := i.Commit(); err != nil {
		return 0, err
	}
	unlock, ok, err := cache.Lock(i.Ctx, importLock(uuid), lockTime)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, apiwrite.FailMessage(http.StatusConflict, alreadyRunning)
	}
	defer unlock()
	token, err := databaseops.Acquire(i.Ctx, cache, uuid)
	if err != nil {
		return 0, err
	}
	if token == "" {
		return 0, apiwrite.FailMessage(http.StatusConflict, databaseops.InProgress)
	}
	defer func() {
		err = errors.Join(err, databaseops.Release(context.WithoutCancel(i.Ctx), cache, uuid, token))
	}()
	for _, operation := range [][2]string{{databaseops.Import, alreadyRunning}, {databaseops.Start, databaseops.InProgress}} {
		running, err := databaseops.Live(i.Unit, uuid, operation[0], i.P.TeamID)
		if err != nil {
			return 0, err
		}
		if err := i.Commit(); err != nil { // Keep the stale activities failed.
			return 0, err
		}
		if running {
			return 0, apiwrite.FailMessage(http.StatusConflict, operation[1])
		}
	}
	script := i.backup() + ".sh"
	i.cleanup = apiwrite.M("container", i.Container, "containerTmpPath", i.backup(), "scriptPath", script, "serverId", i.Server.ID, "operationUuid", i.id)
	commands, err := i.fetch()
	if err == nil {
		commands = append(commands, i.restoreCommands(script)...)
		id, err = activity.Start(i.Unit, i.Server, commands, activity.Options{TypeUUID: uuid, Subject: i.Database, Event: "DatabaseImportFinished", EventData: i.cleanup, Timeout: activity.LongTimeout(),
			Properties: apiwrite.M("operation", databaseops.Import, "resource_kind", i.Kind, "operation_uuid", i.id, "cleanup", i.cleanup)})
	}
	if err == nil {
		err = i.Commit() // Before the reservation ends.
	}
	if err != nil {
		i.abandon()
		return 0, err
	}
	if i.discardUpload != nil {
		i.discardUpload()
	}
	return id, nil
}

// abandon removes the helper container and the copy of the upload from the server, because a start that failed has no
// activity that cleans up. The upload stays for the next try.
func (i *run) abandon() {
	left := apiwrite.M("containerName", i.cleanup.Get("containerName"), "serverTmpPath", i.cleanup.Get("serverTmpPath"))
	if commands := cleanupCommands(left, false, i.id); len(commands) > 0 {
		_, _ = i.Remote.Run(context.WithoutCancel(i.Ctx), i.Server, commands, remote.Opts{IgnoreErrors: true})
	}
}

func (i *run) restoreCommands(script string) []string {
	var commands []string
	if i.kind == "postgresql" {
		commands = append(commands, scanCommand(i.Container, i.backup()))
	}
	file := remote.Quote(script)
	return append(commands,
		"echo "+remote.Quote(base64.StdEncoding.EncodeToString([]byte(i.restoreScript(i.kind, i.backup(), i.sqliteFile, i.source))))+" | base64 -d > "+file,
		"chmod +x "+file,
		"docker cp "+file+" "+remote.Quote(i.Container+":"+script),
		"rm -f "+file,
		// The codes 124 and 255 of the SSH command mean a timeout and a lost connection, so the restore reports its own as 1.
		"docker exec "+remote.Quote(i.Container)+" sh -c "+remote.Quote(`"$0"; status=$?; [ "$status" -ne 124 ] && [ "$status" -ne 255 ] || status=1; exit "$status"`)+" "+file)
}

// fetch returns the commands that put the backup into the database container.
func (i *run) fetch() ([]string, error) {
	switch i.source.kind {
	case "upload":
		return i.fromUpload()
	case "server":
		return i.fromServer()
	case "s3-upload":
		return i.fromBrowserUpload()
	}
	return i.fromStorage()
}

func (i *run) fromUpload() ([]string, error) {
	folder, remove := storage("upload/imports", strconv.FormatInt(i.P.TeamID, 10), i.Database.UUID(), i.uploadID), os.RemoveAll
	if i.uploadID == "" { // The upload of the import form.
		folder, remove = storage("upload", strconv.FormatInt(i.P.TeamID, 10), i.Database.UUID()), func(folder string) error { return os.Remove(filepath.Join(folder, "restore")) }
	}
	local := filepath.Join(folder, "restore")
	info, err := os.Lstat(local)
	if errors.Is(err, os.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return nil, fail("The completed upload was not found.")
	}
	if err != nil {
		return nil, err
	}
	if i.kind == "postgresql" {
		unsafe, err := fileRunsPrograms(local)
		if err != nil {
			return nil, err
		}
		if unsafe {
			_ = os.Remove(local)
			return nil, fail("The uploaded backup contains disallowed PostgreSQL restore directives.")
		}
	}
	if err := i.checkSpace(info.Size()); err != nil {
		return nil, err
	}
	magic := make([]byte, 6)
	file, err := os.Open(local)
	if err != nil {
		return nil, err
	}
	n, _ := file.ReadAt(magic, 0)
	file.Close()
	// scp gives the remote file the mode of the local one, and other users can read /tmp.
	if err := os.Chmod(local, 0o600); err != nil {
		return nil, fail("Could not protect the uploaded backup before the copy to the server.")
	}
	onServer := "/tmp/database-import-" + i.id
	if _, err := i.Remote.Upload(i.Ctx, i.Server, local, onServer, remote.Opts{}); err != nil {
		i.cleanup.Set("serverTmpPath", onServer) // A part of the file can be there.
		return nil, err
	}
	// PHP deletes the upload here. Then a start that fails after the copy makes the user upload the backup again.
	i.discardUpload = func() { _ = remove(folder) }
	commands, err := i.copyIntoContainer(onServer, magic[:n])
	i.cleanup.Set("serverTmpPath", onServer)
	return append(commands, "rm -f "+remote.Quote(onServer)), err
}

var notHex = regexp.MustCompile(`[^0-9a-fA-F]`)

func (i *run) fromServer() ([]string, error) {
	if !strings.HasPrefix(i.path, "/") || unsafePath(i.path) {
		return nil, fail("The server path is invalid.")
	}
	if !i.allows(i.source, i.P.TeamID, i.path) {
		return nil, apiwrite.FailMessage(http.StatusForbidden, ownBackupsOnly)
	}
	out, err := i.Remote.Run(i.Ctx, i.Server, []string{"stat -c %s -- " + remote.Quote(i.path)}, remote.Opts{})
	if err != nil {
		return nil, err
	}
	size := apiwrite.Int(out.Text)
	if size < 1 || size > maxBytes {
		return nil, fail("The backup file is empty or exceeds the 10 GiB limit.")
	}
	if err := i.checkSpace(size); err != nil {
		return nil, err
	}
	if out, err = i.Remote.Run(i.Ctx, i.Server, []string{"head -c 6 -- " + remote.Quote(i.path) + " | od -An -tx1"}, remote.Opts{}); err != nil {
		return nil, err
	}
	digits := notHex.ReplaceAllString(out.Text, "")
	magic, _ := hex.DecodeString(digits[:len(digits)&^1])
	return i.copyIntoContainer(i.path, magic)
}

func (i *run) fromStorage() ([]string, error) {
	bucket, err := i.findStorage()
	if err != nil {
		return nil, err
	}
	key := strings.TrimLeft(i.path, "/")
	if key == "" || unsafePath(key) || extensionOf(path.Base(key)) == "" {
		return nil, fail("The S3 path is invalid.")
	}
	if !i.allows(i.source, i.P.TeamID, key) {
		return nil, apiwrite.FailMessage(http.StatusForbidden, ownBackupsOnly)
	}
	size := int64(-1)
	if bucket.IsS3() {
		size, err = i.objectSize(bucket, key)
	} else {
		var files *storageprobe.Files
		if files, err = bucket.Files(i.Ctx, i.deps()); err != nil {
			return nil, err
		}
		defer files.Close()
		size, err = fileSize(files, key)
	}
	if err != nil {
		return nil, err
	}
	if size < 0 || size > maxBytes {
		return nil, fail("The S3 backup was not found or exceeds the 10 GiB limit.")
	}
	if err := i.checkSpace(size); err != nil {
		return nil, err
	}
	helper := "s3-restore-" + i.id
	transfer := &backupstorage.Transfer{Deps: i.deps(), Storage: bucket, Server: i.Server, Container: helper, Network: i.Network}
	if !bucket.IsS3() {
		return i.fromRclone(backupstorage.Rclone{Transfer: transfer}, key)
	}
	download := ""
	err = i.startHelper(helper, "--network "+remote.Quote(i.Network)+" --name "+remote.Quote(helper)+" "+bucket.EnvOptions(), "Unable to start the S3 restore helper.", func() error {
		transfer.Image = i.image
		var err error
		download, err = transfer.PrepareDownload(i.Ctx, key, helperFile)
		return err
	})
	if err != nil {
		return nil, err
	}
	return append([]string{download}, streamFromHelper(helper, i.Container, i.backup())...), nil
}

// fromRclone needs no helper image: the rclone image has the BusyBox tools of streamFromHelper.
func (i *run) fromRclone(rclone backupstorage.Rclone, key string) ([]string, error) {
	if err := rclone.Start(i.Ctx, nil, 0); err != nil {
		if _, err := i.Remote.Run(i.Ctx, i.Server, []string{rclone.RemoveCommand()}, remote.Opts{IgnoreErrors: true}); err != nil {
			return nil, err
		}
		return nil, fail("Unable to start the restore helper.")
	}
	i.cleanup.Set("containerName", rclone.Container)
	download, err := rclone.DownloadCommand(key, helperFile)
	if err != nil {
		return nil, err
	}
	return append([]string{download}, streamFromHelper(rclone.Container, i.Container, i.backup())...), nil
}

// fileSize is -1 when nothing has the name.
func fileSize(files *storageprobe.Files, name string) (int64, error) {
	if found, err := files.Exists(name); err != nil || !found {
		return -1, err
	}
	return files.Size(name)
}

func (i *run) deps() *live.Deps {
	return &live.Deps{DB: i.DB, Remote: i.Remote, HTTP: i.HTTP, Write: i.Service, Now: i.Now, Key: i.Crypt}
}

func (i *run) findStorage() (*backupstorage.Storage, error) {
	id, err := strconv.ParseInt(i.storage, 10, 64)
	if err != nil || strings.ContainsAny(i.storage, "+-") {
		id = -1
	}
	storages, err := backupstorage.Load(i.Ctx, i.deps(), "id", "team_id=$1 AND (uuid=$2 OR id=$3) AND is_usable", i.P.TeamID, i.storage, id)
	if err != nil {
		return nil, err
	}
	if len(storages) == 0 || storages[0].IsS3() && !outbound.ValidBucketName(storages[0].Bucket) {
		return nil, fail("S3 storage was not found or has an invalid bucket.")
	}
	return storages[0], nil
}

// objectSize is -1 without the object. It makes the requests of Flysystem: exists(), which also looks for a folder, and size().
func (i *run) objectSize(bucket *backupstorage.Storage, key string) (int64, error) {
	if _, err := i.HTTP.S3(i.Ctx, bucket.Storage, "HeadObject", key, nil, nil); err != nil {
		if failure, ok := errors.AsType[*outbound.S3Error](err); !ok || failure.Status != http.StatusNotFound {
			return 0, err
		}
		list, err := i.HTTP.S3(i.Ctx, bucket.Storage, "ListObjectsV2", "", []outbound.Pair{{Name: "list-type", Value: "2"}, {Name: "prefix", Value: strings.TrimRight(key, "/") + "/"}, {Name: "max-keys", Value: "1"}, {Name: "delimiter", Value: "/"}}, nil)
		if err != nil {
			return 0, err
		}
		var found struct{ Contents, CommonPrefixes []struct{} }
		if err := xml.Unmarshal(list.Body, &found); err != nil {
			return 0, err
		}
		if len(found.Contents)+len(found.CommonPrefixes) == 0 {
			return -1, nil
		}
	}
	response, err := i.HTTP.S3(i.Ctx, bucket.Storage, "HeadObject", key, nil, nil)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(response.Header.Get("Content-Length"), 10, 64)
}

var shellCharacters = regexp.MustCompile("\\.\\.|[$()`|;&><\r\n\\x00'\"\\\\]")

func unsafePath(path string) bool { return shellCharacters.MatchString(path) }

// allows is allowsSourcePath(): without write access on the whole team, a user can import only the backups of this database.
func (t Target) allows(s source, team int64, file string) bool {
	if s.anyFile {
		return true
	}
	parts, ok := strings.CutPrefix("/"+strings.TrimLeft(file, "/"), backupstorage.Root+"/databases/")
	names := strings.Split(parts, "/")
	return ok && len(names) == 3 && names[2] != "" && strings.HasSuffix(names[0], "-"+strconv.FormatInt(team, 10)) && strings.HasSuffix(names[1], "-"+t.BackupName)
}

var spaces = regexp.MustCompile(`\s`)

// checkSpace is assertServerHasRoomFor(): the server needs room for two copies. When the free space is unknown, the import starts.
func (i *run) checkSpace(size int64) error {
	quiet := remote.Opts{IgnoreErrors: true}
	out, err := i.Remote.Run(i.Ctx, i.Server, []string{"docker info --format '{{.DockerRootDir}}'"}, quiet)
	if err != nil {
		return err
	}
	folders := remote.Quote("/tmp")
	if root := out.Text; strings.HasPrefix(root, "/") && !spaces.MatchString(root) {
		folders += " " + remote.Quote(root)
	}
	if out, err = i.Remote.Run(i.Ctx, i.Server, []string{"df -Pk -- " + folders}, quiet); err != nil {
		return err
	}
	free := int64(-1)
	for n, line := range strings.Split(out.Text, "\n") {
		columns := strings.Fields(line)
		if n == 0 || len(columns) < 4 {
			continue
		}
		if kilobytes, err := strconv.ParseUint(columns[3], 10, 53); err == nil && (free < 0 || int64(kilobytes)*1024 < free) {
			free = int64(kilobytes) * 1024
		}
	}
	needed := 2*size + freeBytes
	if free < 0 || free >= needed {
		return nil
	}
	return apiwrite.FailMessage(http.StatusInsufficientStorage, fmt.Sprintf(
		"The database server has %.1f GiB free disk space, but the import needs about %.1f GiB: two copies of the backup and 1 GiB that stays free.",
		float64(free)/gibibyte, float64(needed)/gibibyte))
}

// copyIntoContainer decompresses bz2, xz and zip backups in a helper container, because database images do not have these tools.
func (i *run) copyIntoContainer(file string, magic []byte) ([]string, error) {
	compressed := slices.ContainsFunc([]string{"BZh", "\xfd7zXZ\x00", "PK\x03\x04"}, func(prefix string) bool { return strings.HasPrefix(string(magic), prefix) })
	if !compressed {
		return []string{"docker cp " + remote.Quote(file) + " " + remote.Quote(i.Container+":"+i.backup())}, nil
	}
	helper := "backup-decompress-" + i.id
	err := i.startHelper(helper, "--network none --name "+remote.Quote(helper), "Unable to start the backup decompression helper.", func() error { return nil })
	if err != nil {
		return nil, err
	}
	return append([]string{"docker cp " + remote.Quote(file) + " " + remote.Quote(helper+":"+helperFile)}, streamFromHelper(helper, i.Container, i.backup())...), nil
}

// startHelper starts a helper container and prepares it. When a step fails, it removes the container.
func (i *run) startHelper(name, options, message string, prepare func() error) (err error) {
	if i.image, err = dockerconf.HelperImage(i.Ctx, i.DB, config.Get().Paths.Root); err != nil {
		return err
	}
	_, err = i.Remote.Run(i.Ctx, i.Server, []string{removeHelper(name), "docker run -d " + options + " " + remote.Quote(i.image) + " sleep 86400"}, remote.Opts{})
	if err == nil {
		err = prepare()
	}
	if err != nil {
		if _, failed := i.Remote.Run(context.WithoutCancel(i.Ctx), i.Server, []string{removeHelper(name)}, remote.Opts{IgnoreErrors: true}); failed != nil {
			return failed
		}
		return fail(helperFailureMessage(err, message))
	}
	i.cleanup.Set("containerName", name)
	return nil
}

func helperFailureMessage(err error, fallback string) string {
	if unreachable, ok := errors.AsType[*backupstorage.S3Unreachable](err); ok {
		return unreachable.Error()
	}
	return fallback
}
