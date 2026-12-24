package webdata

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/internal/access"
	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/databaseimport"
	"app/internal/inertia"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"

	"github.com/jackc/pgx/v5/pgconn"
)

// registerDatabaseImport adds the backup import of the Svelte pages.
func registerDatabaseImport(app *webauth.App) {
	app.Handle("database.import.state", onImport("view", importState))
	app.Handle("database.import.command", onImport("view", importCommand))
	app.Handle("database.import.activity", onImport("view", importActivity))
	app.HandleSlow("database.import.check-file", onImport("update", checkServerFile))
	app.HandleSlow("database.import.check-s3", onImport("update", checkStorageFile))
	app.Handle("database.import.select-upload", onImport("update", selectUpload))
	app.HandleSlow("database.import.s3-upload.start", onImport("update", mayUpload(startStorageUpload)))
	app.HandleSlow("database.import.s3-upload.complete", onImport("update", mayUpload(completeStorageUpload)))
	app.HandleSlow("database.import.s3-upload.abort", onImport("update", mayUpload(abortStorageUpload)))
	app.HandleSlow("database.import.run", onImport("update", runImport))
	app.HandleUpload("upload.backup", webauth.MaxUpload, uploadBackup)
}

// importPage is a standalone database or a database of a service, in any team of the user.
type importPage struct {
	*databasePage
	kind string
}

func onImport(ability string, fn func(*importPage) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		return inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
			p, err := openImport(c, u, c.Params["kind"], c.Params["uuid"], ability)
			if err != nil {
				return nil, err
			}
			return fn(p)
		})
	}
}

func openImport(c *webauth.Context, u *apiwrite.Unit, kind, uuid, ability string) (*importPage, error) {
	if kind == "database" {
		p, err := webresource.OpenUUID(c, u, "database", uuid)
		if missing, ok := errors.AsType[*webauth.Abort](err); ok && missing.Status == http.StatusNotFound {
			return nil, webauth.NotFound
		}
		if err != nil {
			return nil, err
		}
		return &importPage{&databasePage{p, p.Record}, kind}, p.Authorize(ability)
	}
	part, err := webplace.First(u, "service_database", "id", "uuid=$1 AND service_id IS NOT NULL AND deleted_at IS NULL", uuid)
	if err != nil {
		return nil, err
	}
	if part == nil {
		return nil, webauth.NotFound
	}
	p, err := openPart(c, u, part, ability)
	return &importPage{p, kind}, err
}

// unsupported is ResolveDatabaseImportTarget::unsupported().
func (p *importPage) unsupported() bool {
	name := p.database.Model.Type
	if ofService(p.database) {
		name = partType(p.database)
	}
	return slices.ContainsFunc([]string{"redis", "keydb", "dragonfly", "clickhouse"}, func(engine string) bool { return strings.Contains(name, engine) })
}

// target is ResolveDatabaseImportTarget.
func (p *importPage) target() (target databaseimport.Target, err error) {
	message := "Server not found for this database."
	if ofService(p.database) {
		message = "Server not found for this service database."
		target, err = databaseimport.OfService(p.Unit, p.database, p.Record)
	} else {
		target, err = databaseimport.Standalone(p.Unit, p.database)
	}
	if errors.Is(err, remote.ErrServerNotFound) || noRows(err) {
		err = &webauth.Abort{Status: http.StatusNotFound, Message: message}
	}
	return target, err
}

// typeName is the type of the database for the form.
func (p *importPage) typeName() string {
	if !ofService(p.database) {
		return strings.ReplaceAll(p.database.Model.Type, "_", "-")
	}
	if engine := partEngine(p.database); engine != "" {
		return "standalone-" + cmp.Or(map[string]string{"postgres": "postgresql", "mongo": "mongodb"}[engine], engine)
	}
	return partType(p.database)
}

// call lets a shared action work for the user in the team of the database.
func (p *importPage) call() *apiwrite.Call {
	return &apiwrite.Call{Unit: p.Unit, R: p.R, P: access.Principal{UserID: p.User.ID, TeamID: p.TeamID}}
}

func (p *importPage) isSQLite() bool { return p.database.Model.Type == "standalone_sqlite" }

// fileOf is the SQLite file in the name of a backup, else the first one. It is nil for another database.
func (p *importPage) fileOf(target databaseimport.Target, backup string) any {
	if !p.isSQLite() {
		return nil
	}
	if file := target.RestoreFile(backup); file != nil {
		return *file
	}
	return nil
}

func (p *importPage) refuse(message string) (*webauth.Response, error) {
	return webresource.Error(p.Context, webresource.E(message))
}

// failed shows the message of an error. A missing record, a failure of the database and a request that ended stay errors.
func (p *importPage) failed(err error) (*webauth.Response, error) {
	message, err := p.message(err)
	if err != nil {
		return nil, err
	}
	return p.refuse(message)
}

func (p *importPage) message(err error) (string, error) {
	if _, isDatabase := errors.AsType[*pgconn.PgError](err); isDatabase || p.Err() != nil {
		return "", err
	}
	err = webauth.Translated(err)
	if abort, ok := errors.AsType[*webauth.Abort](err); ok {
		if abort.Status == http.StatusNotFound {
			return "", webauth.NotFound
		}
		return abort.Message, nil
	}
	if command, ok := errors.AsType[*remote.Error](err); ok {
		return command.Message, nil
	}
	if lost, ok := errors.AsType[*outbound.ConnectionError](err); ok {
		return lost.Message, nil
	}
	return err.Error(), nil
}

func importState(p *importPage) (*webauth.Response, error) {
	status, err := p.state()
	if err != nil {
		return nil, err
	}
	running := strings.HasPrefix(status, "running")
	if p.unsupported() || !running {
		return p.JSON(http.StatusOK, inertia.P("unsupported", p.unsupported(), "running", running, "form", nil))
	}
	target, err := p.target()
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	var first *string
	files := []string{}
	if p.isSQLite() {
		if files = databaseimport.SQLiteFiles(p.database); len(files) > 0 {
			first = &files[0]
		}
	}
	saved, err := p.Unit.List("s3_storage", "name", "team_id=$1 AND is_usable", p.TeamID)
	if err != nil {
		return nil, err
	}
	storages := []inertia.Props{}
	for _, storage := range saved {
		storages = append(storages, inertia.P("id", storage.ID(), "name", storage.Get("name"), "description", storage.Get("description")))
	}
	external, err := databaseimport.UploadStorage(p.Unit)
	if err != nil {
		return nil, err
	}
	link := func(name string, more ...string) string {
		return p.Path("database.import."+name, append([]string{"kind", p.kind, "uuid", p.database.UUID()}, more...)...)
	}
	return p.JSON(http.StatusOK, inertia.P("unsupported", false, "running", true, "form", inertia.P(
		"dbType", p.typeName(), "canUpdate", update, "sqliteFiles", files, "sqliteDatabase", first, "storages", storages, "uploadsToS3", external != 0,
		"command", databaseimport.Preview(target, databaseimport.Options{SQLiteFile: first}),
		"urls", inertia.P("upload", p.Path("upload.backup", "databaseUuid", p.database.UUID()), "command", link("command"), "checkFile", link("check-file"),
			"selectUpload", link("select-upload"), "checkS3", link("check-s3"), "s3UploadStart", link("s3-upload.start"), "s3UploadComplete", link("s3-upload.complete"),
			"s3UploadAbort", link("s3-upload.abort"), "run", link("run"), "activity", link("activity", "activity", "0")))))
}

var importOptions = []apiwrite.FieldRules{
	apiwrite.F("dumpAll", "nullable|boolean"),
	apiwrite.F("replaceExisting", "nullable|boolean"),
	apiwrite.F("keepOwners", "nullable|boolean"),
	apiwrite.F("restoreMysqlUsers", "nullable|boolean"),
	apiwrite.F("sqliteDatabase", "nullable|string|max:1024"),
}

func (p *importPage) options() (databaseimport.Options, error) {
	form := p.Form()
	if errs := form.Validate(nil, importOptions...); errs.Any() {
		return databaseimport.Options{}, webauth.Errors(errs)
	}
	options := databaseimport.Options{Kind: "upload", AnyFile: usesTeamCredentials(p.Page), DumpAll: form.Boolean("dumpAll", false), ReplaceExisting: form.Boolean("replaceExisting", false),
		KeepOwners: form.Boolean("keepOwners", false), RestoreMySQLUsers: form.Boolean("restoreMysqlUsers", false)}
	if p.isSQLite() {
		files, file := databaseimport.SQLiteFiles(p.database), form.Text("sqliteDatabase")
		if !slices.Contains(files, file) && len(files) > 0 {
			file = files[0]
		}
		if len(files) > 0 {
			options.SQLiteFile = &file
		}
	}
	return options, nil
}

func importCommand(p *importPage) (*webauth.Response, error) {
	options, err := p.options()
	if err != nil {
		return nil, err
	}
	target := databaseimport.Target{Type: p.database.Model.Type, Image: p.database.Text("image")}
	if ofService(p.database) {
		target.Type = partType(p.database)
	}
	return p.JSON(http.StatusOK, inertia.P("command", databaseimport.Preview(target, options), "sqliteDatabase", options.SQLiteFile))
}

// importActivity reads the output of an import. Only a user who can change the database reads it.
func importActivity(p *importPage) (*webauth.Response, error) {
	output, exit, err := activity.OutputOf(p.Unit, p.Params["activity"], p.database)
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	if output == nil || !update {
		return nil, webauth.NotFound
	}
	return p.JSON(http.StatusOK, inertia.P("output", *output, "exitCode", exit))
}

func (p *importPage) valid(fields ...apiwrite.FieldRules) (apiwrite.Input, error) {
	form := p.Form()
	if errs := form.Validate(nil, fields...); errs.Any() {
		return form, webauth.Errors(errs)
	}
	return form, nil
}

var (
	importPath    = apiwrite.F("path", "nullable|string|max:4096")
	importStorage = apiwrite.F("storageId", "nullable|integer")
)

func checkServerFile(p *importPage) (*webauth.Response, error) {
	form, err := p.valid(importPath)
	if err != nil {
		return nil, err
	}
	path := form.Text("path")
	if phpvalue.Trim(path) == "" {
		return p.JSON(http.StatusOK, inertia.P("ok", false))
	}
	target, err := p.target()
	if err != nil {
		return nil, err
	}
	if err := databaseimport.CheckServerFile(p.call(), target, path, usesTeamCredentials(p.Page)); err != nil {
		return p.failed(err)
	}
	return webresource.Toasts(p.Context, inertia.P("ok", true, "sqliteDatabase", p.fileOf(target, path)), toast("success", "The file exists."))
}

func selectUpload(p *importPage) (*webauth.Response, error) {
	form, err := p.valid(apiwrite.F("name", "nullable|string|max:1024"))
	if err != nil {
		return nil, err
	}
	if !databaseimport.HasUpload(p.call(), p.database) {
		return p.refuse("The uploaded file was not found. Please upload it again.")
	}
	target := databaseimport.Target{SQLiteFiles: databaseimport.SQLiteFiles(p.database)}
	return p.JSON(http.StatusOK, inertia.P("ok", true, "toasts", []any{}, "sqliteDatabase", p.fileOf(target, form.Text("name"))))
}

// storagePath is ImportForm::updatedS3Path().
func storagePath(path string) string {
	if path == "" {
		return ""
	}
	return "/" + strings.TrimLeft(phpvalue.Trim(path), "/")
}

// onlyS3 leaves an SFTP, FTPS or WebDAV storage of the team to PHP.
func (p *importPage) onlyS3(id int64) error {
	other, err := p.Unit.Exists("s3_storages WHERE id=$1 AND team_id=$2 AND type<>'s3'", id, p.TeamID)
	if err == nil && other {
		err = webresource.Unported("a backup storage without S3")
	}
	return err
}

func checkStorageFile(p *importPage) (*webauth.Response, error) {
	form, err := p.valid(importStorage, importPath)
	if err != nil {
		return nil, err
	}
	id, path := apiwrite.Int(form.Get("storageId")), storagePath(form.Text("path"))
	if err := p.onlyS3(id); err != nil {
		return nil, err
	}
	target, err := p.target()
	if err != nil {
		return nil, err
	}
	size, err := databaseimport.CheckStorageFile(p.call(), target, id, path, usesTeamCredentials(p.Page))
	if err != nil {
		return p.failed(err)
	}
	return webresource.Toasts(p.Context, inertia.P("ok", true, "path", path, "size", size, "sizeText", formatBytes(size), "sqliteDatabase", p.fileOf(target, strings.TrimLeft(path, "/"))),
		toast("success", webresource.E("File found in the storage. Size: "+formatBytes(size))))
}

// runImport is DatabaseImportController::run(): it starts the import after the password confirmation.
func runImport(p *importPage) (*webauth.Response, error) {
	form, err := p.valid(apiwrite.F("source", "required|string|in:upload,s3-upload,server,s3"), importPath, importStorage, apiwrite.F("uploadId", "nullable|string"))
	if err != nil {
		return nil, err
	}
	kind, path, storage := form.Text("source"), form.Text("path"), apiwrite.Int(form.Get("storageId"))
	if kind == "s3" {
		if err := p.onlyS3(storage); err != nil {
			return nil, err
		}
	}
	if err := p.EnsurePassword(form.Text("password")); err != nil {
		return nil, err
	}
	target, err := p.target()
	if err != nil {
		return nil, err
	}
	problem := ""
	switch {
	case !target.ValidContainer():
		problem = "Invalid container name."
	case kind == "server" && !phpvalue.Filled(path), kind == "s3-upload" && !phpvalue.Filled(form.Text("uploadId")):
		problem = "Please select a file to import."
	case kind == "s3" && (storage == 0 || !phpvalue.Filled(path)):
		problem = "Please select a storage and provide a path first."
	case target.Server.TeamID != p.TeamID:
		problem = "Server not found. Please refresh the page."
	}
	if problem != "" {
		// The selected file stays.
		return webresource.Toasts(p.Context, inertia.P("keepFile", true), toast("error", webresource.E(problem)))
	}
	options, err := p.options()
	if invalid, ok := errors.AsType[*webauth.Invalid](err); ok {
		return p.refuse(invalid.Summary())
	}
	if err != nil {
		return nil, err
	}
	options.Kind = kind
	switch kind {
	case "server":
		options.Path = path
	case "s3":
		options.Path, options.Storage = storagePath(path), storage
	case "s3-upload":
		options.Upload = form.Text("uploadId")
	}
	id, err := databaseimport.Run(p.call(), target, options)
	if err != nil {
		return p.failed(err)
	}
	toasts := []webresource.Toast{}
	if kind == "s3" {
		toasts = append(toasts, toast("info", "Restoring database from the storage. Progress will be shown in the activity monitor..."))
	}
	return webresource.Toasts(p.Context, inertia.P("ok", true, "activityId", id), toasts...)
}

// mayUpload is the second check of s3UploadDatabase().
func mayUpload(fn func(*importPage) (*webauth.Response, error)) func(*importPage) (*webauth.Response, error) {
	return func(p *importPage) (*webauth.Response, error) {
		if !ofService(p.database) {
			if err := p.Authorize("uploadBackup"); err != nil {
				return nil, err
			}
		} else if allowed, err := p.Can("uploadBackup"); err != nil || !allowed {
			return nil, errors.Join(err, webauth.Forbidden)
		}
		return fn(p)
	}
}

func startStorageUpload(p *importPage) (*webauth.Response, error) {
	form, err := p.valid(apiwrite.F("filename", "required|string|max:1024"), apiwrite.F("size", "required|integer|min:0"), apiwrite.F("previousUploadId", "nullable|string"))
	if err != nil {
		return nil, err
	}
	previous, err := databaseimport.FindS3Upload(p.call(), p.database, form.Text("previousUploadId"))
	if err == nil && previous != nil {
		err = previous.DiscardForm(p.call())
	}
	if err != nil {
		return nil, err
	}
	upload, parts, err := databaseimport.StartS3Upload(p.call(), p.database, form.Text("filename"), apiwrite.Int(form.Get("size")))
	if err != nil {
		return p.failed(err)
	}
	return p.JSON(http.StatusOK, inertia.P("ok", true, "uploadId", upload.ID, "partSize", databaseimport.S3PartSize, "parts", parts))
}

func completeStorageUpload(p *importPage) (*webauth.Response, error) {
	upload, err := p.storageUpload()
	if err != nil {
		return nil, err
	}
	if upload == nil {
		return p.refuse("The upload was not found. Please upload the file again.")
	}
	if err := upload.Complete(p.call()); err != nil {
		return p.failed(errors.Join(err, upload.DiscardForm(p.call())))
	}
	if err := databaseimport.DiscardUpload(p.call(), p.database); err != nil {
		return nil, err
	}
	target := databaseimport.Target{SQLiteFiles: databaseimport.SQLiteFiles(p.database)}
	return p.JSON(http.StatusOK, inertia.P("ok", true, "toasts", []any{}, "name", upload.Name, "sizeText", formatBytes(upload.Size), "sqliteDatabase", p.fileOf(target, upload.Name)))
}

func abortStorageUpload(p *importPage) (*webauth.Response, error) {
	upload, err := p.storageUpload()
	if err == nil && upload != nil {
		err = upload.DiscardForm(p.call())
	}
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("ok", true, "toasts", []any{}))
}

// storageUpload finds the upload of the field "uploadId" of this database.
func (p *importPage) storageUpload() (*databaseimport.S3Upload, error) {
	form, err := p.valid(apiwrite.F("uploadId", "nullable|string"))
	if err != nil {
		return nil, err
	}
	return databaseimport.FindS3Upload(p.call(), p.database, form.Text("uploadId"))
}

// uploadBackup is UploadController::upload(). It finds only databases of the team of the session.
func uploadBackup(c *webauth.Context) (*webauth.Response, error) {
	return inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
		refuse := func(status int, message string) (*webauth.Response, error) {
			return c.JSON(status, inertia.P("error", message))
		}
		uuid, kind := c.Params["databaseUuid"], "database"
		part, err := u.Exists("service_databases WHERE uuid=$1 AND deleted_at IS NULL", uuid)
		if err != nil {
			return nil, err
		}
		if part {
			kind = "service-database"
		}
		p, err := openImport(c, u, kind, uuid, "uploadBackup")
		if missing, ok := errors.AsType[*webauth.Abort](err); ok && missing.Status == http.StatusNotFound || p != nil && p.databasePage != nil && p.TeamID != c.Team.ID {
			return refuse(http.StatusNotFound, "Database not found.")
		}
		if err != nil {
			return nil, err
		}
		external, err := databaseimport.UploadStorage(u)
		if err != nil {
			return nil, err
		}
		if external != 0 {
			return refuse(http.StatusConflict, "Uploads go to an S3 storage on this instance. Reload the page.")
		}
		file := c.Files["file"]
		answer, err := databaseimport.ReceiveForm(p.call(), p.database, databaseimport.FormUpload{Path: file.Path, Name: file.Name, Size: file.Size, Session: c.Session.ID(), Input: c.Form()})
		if refused, ok := errors.AsType[*webauth.Abort](webauth.Translated(err)); err != nil && ok {
			return refuse(refused.Status, refused.Message)
		}
		if err != nil {
			return nil, err
		}
		return c.JSON(http.StatusOK, answer)
	})
}
