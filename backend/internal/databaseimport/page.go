package databaseimport

import (
	"crypto/md5"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/notify"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/storageprobe"
	"app/models"
)

// Options are the choices of the import form.
type Options struct {
	Kind             string // "upload", "s3-upload", "server" or "s3"
	Path             string
	Upload           string // The ID of the upload in the storage of the instance.
	Storage          int64
	SQLiteFile       *string
	PostgresDatabase string
	CreateDatabase   bool

	DumpAll, ReplaceExisting, KeepOwners, RestoreMySQLUsers bool

	// AnyFile is the policy useTeamCredentials. Without it, the user can import only the backups of this database.
	AnyFile bool
}

func (o Options) source() source {
	return source{postgresDatabase: o.PostgresDatabase, createDatabase: o.CreateDatabase, kind: o.Kind, path: o.Path, uploadID: o.Upload, storage: strconv.FormatInt(o.Storage, 10), sqliteFile: o.SQLiteFile, anyFile: o.AnyFile,
		dumpAll: o.DumpAll, replaceExisting: o.ReplaceExisting, keepOwners: o.KeepOwners, restoreMySQLUsers: o.RestoreMySQLUsers}
}

// Preview is BuildDatabaseImportCommandPreview: the script that an import with these options runs. It needs no server.
func Preview(t Target, o Options) string {
	kind := kindOf(t.Type)
	if o.source().checkTarget(kind) != nil || kind == "" || kind == "sqlite" && o.SQLiteFile == nil {
		return ""
	}
	file := ""
	if o.SQLiteFile != nil {
		file = *o.SQLiteFile
	}
	return t.restoreScript(kind, "<temp_backup_file>", file, o.source())
}

// RestoreFile is StandaloneSqlite::defaultRestoreFile(): the file in the name of the backup, else the first one, or nil.
func (t Target) RestoreFile(backup string) *string {
	file, err := t.sqliteTarget(source{path: backup})
	if err != nil {
		return nil
	}
	return &file
}

// ValidContainer tells whether an import can use the container.
func (t Target) ValidContainer() bool {
	return apiwrite.PatternOf("CONTAINER_NAME_PATTERN").Match(t.Container)
}

// Run is RunDatabaseImport. The team of c.P is that of the database. It returns the ID of the activity.
func Run(c *apiwrite.Call, t Target, o Options) (int64, error) {
	if o.Kind != "upload" {
		if err := DiscardUpload(c, t.Database); err != nil {
			return 0, err
		}
	}
	id, err := begin(c, t, o.source())
	if err != nil {
		return 0, err
	}
	event, kind := "ui.database.import_started", "file"
	switch o.Kind {
	case "s3":
		event, kind = "ui.database.restore_started", "s3"
	case "s3-upload":
		kind = "s3_upload"
	}
	context := apiwrite.M("team_id", c.P.TeamID, "database_uuid", t.Database.UUID(), "database_name", t.Database.Get("name"), "source", kind, "replace_existing", o.ReplaceExisting, "postgres_database", auditText(o.PostgresDatabase), "create_database", o.CreateDatabase)
	if o.Kind == "s3" {
		context.Set("storage_id", o.Storage)
	}
	return id, c.Audit(event, context)
}

func stagedForm(c *apiwrite.Call, database *apiwrite.Record) string {
	return storage("upload", strconv.FormatInt(c.P.TeamID, 10), database.UUID(), "restore")
}

// HasUpload tells whether the form has a completed upload.
func HasUpload(c *apiwrite.Call, database *apiwrite.Record) bool {
	info, err := os.Lstat(stagedForm(c, database))
	return err == nil && info.Mode().IsRegular()
}

// DiscardUpload deletes an upload that was not imported. An import that runs can still read it.
func DiscardUpload(c *apiwrite.Call, database *apiwrite.Record) error {
	cache, err := c.Cache()
	if err != nil {
		return err
	}
	unlock, ok, err := cache.Lock(c.Ctx, importLock(database.UUID()), time.Minute)
	if err != nil || !ok {
		return err
	}
	defer unlock()
	if err := os.Remove(stagedForm(c, database)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

var (
	safeServerPath = apiwrite.Regex(`/^[a-zA-Z0-9.\-_\/\s]+$/`)
	safeStorageKey = apiwrite.Regex(`/^[a-zA-Z0-9.\-_\/\s+@=]+$/`)
)

func dangerous(path string) bool {
	return strings.Contains(path, "..") || strings.Contains(path, "$(") || strings.ContainsAny(path, "`|;&><\n\r\x00'\"\\")
}

// CheckServerFile is CheckDatabaseImportServerFile. It commits before the command.
func CheckServerFile(c *apiwrite.Call, t Target, file string, anyFile bool) error {
	if !strings.HasPrefix(file, "/") || dangerous(file) || !safeServerPath.Match(file) {
		return fail("Invalid file path. Path must be absolute and contain only safe characters (alphanumerics, dots, dashes, underscores, slashes).")
	}
	if !t.allows(source{anyFile: anyFile}, c.P.TeamID, file) {
		return fail(ownBackupsOnly)
	}
	if err := c.Commit(); err != nil {
		return err
	}
	out, err := c.Remote.Run(c.Ctx, t.Server, []string{"ls -l " + remote.Quote(file)}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return err
	}
	if phpvalue.Trim(out.Text) == "" {
		return fail("The file does not exist or has been deleted.")
	}
	return DiscardUpload(c, t.Database)
}

// CheckStorageFile is CheckDatabaseImportS3File for an S3 storage of the team. It returns the size of the file and commits
// before the requests. The error of a missing storage is apiwrite.NotFound.
func CheckStorageFile(c *apiwrite.Call, t Target, storageID int64, file string, anyFile bool) (int64, error) {
	if storageID == 0 {
		return 0, fail("Please select a storage.")
	}
	if phpvalue.Trim(file) == "" {
		return 0, fail("Please provide a file path.")
	}
	key := strings.TrimLeft(file, "/")
	if key == "" || key == "0" || dangerous(key) || !safeStorageKey.Match(key) {
		return 0, fail("Invalid file path. Path must contain only safe characters (alphanumerics, dots, dashes, underscores, slashes).")
	}
	if !t.allows(source{anyFile: anyFile}, c.P.TeamID, key) {
		return 0, fail(ownBackupsOnly)
	}
	i := &run{Call: c, Target: t}
	storages, err := backupstorage.Load(c.Ctx, i.deps(), "id", "team_id=$1 AND id=$2", c.P.TeamID, storageID)
	if err != nil {
		return 0, err
	}
	if len(storages) == 0 {
		return 0, apiwrite.NotFound("Storage")
	}
	bucket := storages[0]
	if bucket.IsS3() && !outbound.ValidBucketName(bucket.Bucket) {
		return 0, fail("Invalid S3 bucket name. Bucket name must contain only letters, numbers, dots, and dashes, and must follow S3 bucket naming rules.")
	}
	if err := c.Commit(); err != nil {
		return 0, err
	}
	size, err := i.checkedSize(bucket, storageID, key)
	if err == nil && size < 0 {
		err = fail("File not found in the storage. Please check the path.")
	}
	return size, err
}

func (i *run) checkedSize(bucket *backupstorage.Storage, id int64, key string) (int64, error) {
	if bucket.IsS3() {
		if err := i.testStorage(id); err != nil {
			return 0, err
		}
		return i.objectSize(bucket, key)
	}
	// Before the test, which takes a new host key of an SFTP storage.
	files, err := bucket.Files(i.Ctx, i.deps())
	if err != nil {
		return 0, err
	}
	defer files.Close()
	if err := i.testStorage(id); err != nil {
		return 0, err
	}
	return fileSize(files, key)
}

var errKeepRow = errors.New("the test does not change the storage")

// testStorage is testConnection() without shouldSave: a failed check does not mark the storage as unusable.
func (i *run) testStorage(id int64) error {
	message := ""
	err := i.Service.InTx(i.Ctx, func(u *apiwrite.Unit) error {
		row, err := models.Load[models.S3Storage](u.Ctx, "id=$1", id)
		if err != nil {
			return err
		}
		if row == nil {
			return apiwrite.NotFound("Storage")
		}
		if message, err = storageprobe.Test(u, i.deps(), notify.AppURL()+"/settings/advanced", row, false); err != nil {
			return err
		}
		return errKeepRow
	})
	if !errors.Is(err, errKeepRow) {
		return err
	}
	if message != "" {
		return fail(message)
	}
	return nil
}

// listedExtensions is ALLOWED_EXTENSIONS in the order of its message.
var listedExtensions = []string{"sql", "sql.gz", "gz", "zip", "tar", "tar.gz", "tgz", "dump", "bak", "bson", "bson.gz", "archive", "archive.gz", "bz2", "xz", "dmp", "db", "db.gz", "sqlite", "sqlite.gz", "sqlite3", "sqlite3.gz"}

// FormUpload is one request of the upload of the import form.
type FormUpload struct {
	Path, Name string
	Size       int64
	Session    string // The ID of the session, which is in the names of the chunks.
	Input      apiwrite.Input
}

// ReceiveForm is UploadController::upload() after its access check. The upload replaces the last one of the database. Its
// errors are apiwrite.FailMessage.
func ReceiveForm(c *apiwrite.Call, database *apiwrite.Record, f FormUpload) (_ *apiwrite.Map, err error) {
	in := f.Input
	name := f.Name[strings.LastIndexAny(f.Name, `/\`)+1:]
	extension := extensionOf(name)
	if extension == "" {
		return nil, fail("Unsupported file type. Allowed extensions: " + strings.Join(listedExtensions, ", "))
	}
	declared := apiwrite.Int(in.Get("dztotalfilesize"))
	if declared > maxBytes {
		return nil, fail("File exceeds maximum allowed size of 10 GiB.")
	}
	chunks := int64(1)
	if in.Has("dztotalchunkcount") {
		chunks = apiwrite.Int(in.Get("dztotalchunkcount"))
	}
	if chunks > 1 && declared <= 0 {
		return nil, fail("The total file size is required for an upload in more than one chunk.")
	}
	chunked, index := in.Has("dzuuid") && in.Has("dztotalchunkcount") && in.Has("dzchunkindex"), int64(0)
	if chunked {
		index = apiwrite.Int(in.Get("dzchunkindex"))
	}
	client := in.Text("dzuuid")
	upload := fmt.Sprintf("%d:ui:%d:%s", c.P.TeamID, c.P.UserID, client)
	if client == "" || client == "0" {
		upload += phpvalue.UUID()
	}
	if err := reserve(c, upload, declared, index, f.Size); err != nil {
		return nil, err
	}
	file := f.Path
	if chunked {
		part := strings.Map(func(r rune) rune {
			if r == '/' || r == '\\' || unicode.Is(unicode.C, r) {
				return -1
			}
			return r
		}, client)
		part = part[:min(40, len(part))]
		if strings.Contains(part, "..") || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") {
			return nil, errors.New("the ID of an upload has the name of a folder")
		}
		complete, percentage, err := receive(file, fmt.Sprintf("dz-%x-%s-%s", md5.Sum([]byte(name)), f.Session, part), index+1, chunks)
		if err != nil {
			return nil, err
		}
		if complete == "" {
			return apiwrite.M("done", percentage, "status", true), nil
		}
		file = complete
		defer os.Remove(file)
	}
	defer func() { err = errors.Join(err, release(c, upload)) }()
	size, sample, err := inspect(file)
	if err != nil {
		return nil, err
	}
	if size > maxBytes || !matches(extension, sample, size) {
		return nil, fail("Uploaded file failed validation.")
	}
	folder, err := makeFolder("upload", strconv.FormatInt(c.P.TeamID, 10), database.UUID())
	if err != nil {
		return nil, err
	}
	return apiwrite.M("mime_type", strings.ReplaceAll(mimeType(sample), "/", "-")), move(file, filepath.Join(folder, "restore"))
}
