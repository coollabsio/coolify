package webdata

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/containerfiles"
	"app/internal/databaseops"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/webauth"
	"app/internal/webresource"
	"app/internal/websession"
)

// maxUpload is ResourceFileBrowser::MAX_UPLOAD_KILOBYTES.
const maxUpload = 256000

var fileActions = []string{"load", "list", "create", "chmod", "rename", "delete", "read", "write", "upload", "download", "downloads"}

// files is the file browser of one resource. It has all rows, so that no transaction is open while a server works.
type files struct {
	*webauth.Context
	class     string
	id        int64
	page      *webresource.Page
	server    *stopping.Server
	image     string
	isRunning bool
	// parts are the containers of the running parts of a service.
	parts []string
}

// openFiles is authorizeFileAccess(): the terminal gate and the view policy. The lookup finds only resources of the
// session team.
func openFiles(p *webresource.Page) (*files, error) {
	if !p.Context.Team.Admin() {
		return nil, webauth.Forbidden
	}
	if err := p.Authorize("view"); err != nil {
		return nil, err
	}
	f := &files{Context: p.Context, page: p, class: p.Record.Model.Class, id: p.Record.ID()}
	status, err := p.Status()
	f.isRunning = strings.Contains(status, "running")
	if p.Type == "application" {
		f.isRunning = strings.HasPrefix(status, "running")
	}
	return f, err
}

// shortened is Str::limit($name, 10).
func shortened(name string) string {
	if short := phpvalue.Limit(name, 10); short != name {
		return short + "..."
	}
	return name
}

// load reads what a command on the server needs.
func (f *files) load() error {
	p := f.page
	id := p.Record.Raw("server_id")
	if p.Type != "service" {
		found, err := destinationServer(p)
		if err != nil {
			return err
		}
		if found == nil {
			return errors.New("the resource has no server")
		}
		id = *found
	}
	var err error
	if f.server, err = stopping.LoadServer(f, f.App.DB, apiwrite.Int(id), false); err != nil {
		return err
	}
	if f.server == nil {
		return errors.New("the server is gone")
	}
	if f.image, err = dockerconf.HelperImage(f, f.App.DB, os.Getenv("COOLIFY_ROOT")); err != nil {
		return err
	}
	if p.Type != "service" {
		return nil
	}
	for _, kind := range []string{"service_application", "service_database"} {
		parts, err := p.Unit.List(kind, "id", "service_id=$1", p.Record.ID())
		if err != nil {
			return err
		}
		for _, part := range parts {
			if strings.Contains(part.Text("status"), "running") {
				f.parts = append(f.parts, part.Text("name")+"-"+p.Record.UUID())
			}
		}
	}
	return nil
}

var containerName = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z`)

// containers are the names of the running containers of the resource. It is empty for a resource that is stopped.
func (f *files) containers() ([]string, error) {
	names := []string{}
	if !f.isRunning {
		return names, nil
	}
	switch f.page.Type {
	case "service":
		names = append(names, f.parts...)
	case "database":
		names = append(names, f.page.Record.UUID())
	default:
		env := stopping.Deps{Env: &serverstate.Env{DB: f.App.DB, Remote: f.App.Write.Remote}}
		found, err := env.ApplicationContainers(f, f.server, f.page.Record.UUID(), 0, false)
		if err != nil {
			return nil, err
		}
		for _, container := range found {
			if container.State == "running" {
				names = append(names, container.Names)
			}
		}
	}
	return slices.DeleteFunc(names, func(name string) bool { return !containerName.MatchString(name) }), nil
}

func (f *files) filesystem(container string, helper bool) *containerfiles.Filesystem {
	return &containerfiles.Filesystem{Remote: f.App.Write.Remote, Server: f.server.Server.Server, Container: container, Helper: helper, Image: f.image}
}

// filesPage is FileBrowserController::show().
func filesPage(p *webresource.Page) (*webauth.Response, error) {
	f, err := openFiles(p)
	if err != nil {
		return nil, err
	}
	var urls inertia.Props
	for _, name := range fileActions {
		urls = append(urls, inertia.Prop{Name: name, Value: p.Link("files." + name)})
	}
	route := p.Context.Route.Name
	return p.Render("Resource/Files", inertia.P(
		"title", shortened(p.Record.Text("name"))+" > Files | Coolify",
		"layout", inertia.Lazy(func() (any, error) { return webresource.Layout(p, route) }),
		"navContext", webresource.NavContext(p),
		"breadcrumbs", inertia.Lazy(func() (any, error) { return webresource.Breadcrumbs(p) }),
		"files", inertia.P("containerRunning", f.isRunning, "maxUploadKilobytes", maxUpload, "urls", urls),
	))
}

// stopped is the state of a resource without the container.
func stopped() inertia.Props {
	return inertia.P("containerRunning", false, "containers", []string{}, "container", nil, "path", "", "breadcrumbs", []any{},
		"useHelper", false, "shellUnavailable", false, "helperError", nil, "entries", []any{})
}

// fileReason is the message of an exception of the file browser.
func fileReason(err error) (string, bool) {
	if message, ok := reason(err); ok {
		return message, true
	}
	if failed, ok := errors.AsType[*remote.Error](err); ok {
		return failed.Message, true
	}
	if refused, ok := errors.AsType[containerfiles.Refusal](err); ok {
		return refused.Error(), true
	}
	if refused, ok := errors.AsType[containerfiles.UnsafePath](err); ok {
		return refused.Error(), true
	}
	return "", false
}

func (f *files) failed(err error, data ...any) (*webauth.Response, error) {
	if refused, ok := errors.AsType[*remote.Error](err); ok && strings.HasPrefix(refused.Message, "No query results for model") {
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: refused.Message}
	}
	message, ok := fileReason(err)
	if !ok {
		return nil, err
	}
	return webresource.Toasts(f.Context, inertia.P(data...), toast("error", webresource.E(message)))
}

// place is the folder that the client has open.
type place struct {
	*files
	containers []string
	container  string
	path       string
	hasPath    bool
	helper     bool
}

func (p *place) system() *containerfiles.Filesystem { return p.filesystem(p.container, p.helper) }

// state lists the folder.
func (p *place) state() (inertia.Props, error) {
	listing, err := p.system().Browse(p, p.path)
	if err != nil {
		return nil, err
	}
	entries := []inertia.Props{}
	for _, e := range listing.Entries {
		size, modified := "-", "-"
		if e.Type != "dir" {
			size = formatBytes(e.Size)
		}
		if e.Modified != 0 {
			modified = time.Unix(e.Modified, 0).UTC().Format(time.DateTime)
		}
		entries = append(entries, inertia.P("name", e.Name, "type", e.Type, "size", e.Size, "mtime", e.Modified, "perms", e.Perms,
			"owner", e.Owner, "group", e.Group, "sizeLabel", size, "mtimeLabel", modified))
	}
	var hint any
	if listing.HelperError != "" {
		hint = listing.HelperError
	}
	return inertia.P("containerRunning", true, "containers", p.containers, "container", p.container, "path", p.path,
		"breadcrumbs", containerfiles.Breadcrumbs(p.path), "useHelper", listing.Helper, "shellUnavailable", listing.Unavailable,
		"helperError", hint, "entries", entries), nil
}

// formatBytes is formatBytes().
func formatBytes(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	units, value, unit := []string{"B", "KB", "MB", "GB", "TB", "PB"}, float64(bytes), 0
	for value >= 1024 && unit < len(units)-1 {
		value, unit = value/1024, unit+1
	}
	return strconv.FormatFloat(math.Round(value*100)/100, 'f', -1, 64) + " " + units[unit]
}

// child is the entry that a field of the request names.
func (p *place) child(field string) (string, error) {
	return containerfiles.ChildPath(p.path, p.Input.String(field))
}

// loadFiles is FileBrowserController::load().
func loadFiles(c *webauth.Context) (*webauth.Response, error) {
	f, err := prepare(c, nil, (*files).load)
	if err != nil {
		return nil, err
	}
	state, err := func() (inertia.Props, error) {
		containers, err := f.containers()
		if err != nil || len(containers) == 0 {
			return stopped(), err
		}
		p := &place{files: f, containers: containers, container: containers[0]}
		if p.path, err = p.system().DefaultRoot(p); err != nil {
			return nil, err
		}
		return p.state()
	}()
	if err != nil {
		return f.failed(err, "loadFailed", true)
	}
	return c.JSON(http.StatusOK, inertia.P("state", state))
}

var fileFields = []apiwrite.FieldRules{
	apiwrite.F("container", "required|string|max:255"),
	apiwrite.F("path", "required", "string", "starts_with:/", "max:4096", `not_regex:/\x00/`),
	apiwrite.F("useHelper", "boolean"),
}

// prepare finds the resource and checks the access, then the shared fields. Its transaction ends before a command runs.
func prepare(c *webauth.Context, fields []apiwrite.FieldRules, load func(*files) error) (f *files, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		p, err := webresource.Open(c, u)
		if err != nil {
			return err
		}
		if f, err = openFiles(p); err != nil {
			return err
		}
		if errs := c.Form().Validate(nil, fields...); errs.Any() {
			return webauth.Errors(errs)
		}
		return load(f)
	})
	return f, err
}

// fileAction is FileBrowserController::run(). fn gives an answer, or a message for the new state of the folder.
func fileAction(own []apiwrite.FieldRules, fn func(p *place) (answer *webauth.Response, message string, err error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		if errs := c.Form().Validate(nil, own...); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		fields := fileFields
		if c.Route.Name[strings.LastIndexByte(c.Route.Name, '.')+1:] == "list" {
			fields = slices.Clone(fileFields)
			fields[1] = apiwrite.F("path", "nullable", "string", "starts_with:/", "max:4096", `not_regex:/\x00/`)
		}
		f, err := prepare(c, fields, (*files).load)
		if err != nil {
			return nil, err
		}
		p := &place{files: f, container: c.Input.String("container"), path: c.Input.String("path"), helper: c.Input.Bool("useHelper")}
		p.hasPath = c.Input["path"] != nil
		if p.path != "/" {
			p.path = strings.TrimRight(p.path, "/")
		}
		if p.containers, err = f.containers(); err != nil {
			return f.failed(err)
		}
		if !slices.Contains(p.containers, p.container) {
			response, err := webresource.Toasts(c, inertia.P("state", stopped()), toast("error", "Container is not running."))
			if err == nil {
				response.Status = http.StatusConflict
			}
			return response, err
		}
		response, message, err := fn(p)
		if response != nil {
			return response, nil
		}
		var state inertia.Props
		if err == nil {
			state, err = p.state()
		}
		if err != nil {
			return f.failed(err)
		}
		if message == "" {
			return c.JSON(http.StatusOK, inertia.P("state", state))
		}
		return webresource.Toasts(c, inertia.P("state", state), toast("success", message))
	}
}

// linkThroughHelper answers for a symlink that the helper container would resolve in its own file system.
func (p *place) linkThroughHelper() (*webauth.Response, error) {
	if !p.helper {
		return nil, nil
	}
	listing, err := p.system().Browse(p, p.path)
	if err != nil {
		return nil, err
	}
	name := p.Input.String("name")
	if !slices.ContainsFunc(listing.Entries, func(e containerfiles.Entry) bool { return e.Name == name && e.Type == "symlink" }) {
		return nil, nil
	}
	return webresource.Error(p.Context, "Symlinks cannot be opened in a container without a shell. Open the target path instead.")
}

func listFiles(p *place) (*webauth.Response, string, error) {
	if !p.hasPath {
		p.helper = false
		var err error
		p.path, err = p.system().DefaultRoot(p)
		return nil, "", err
	}
	if p.Input.String("name") == "" {
		return nil, "", nil
	}
	if response, err := p.linkThroughHelper(); response != nil || err != nil {
		return response, "", err
	}
	target, err := p.child("name")
	p.path = target
	return nil, "", err
}

func createFile(p *place) (*webauth.Response, string, error) {
	target, err := p.child("name")
	if err != nil {
		return nil, "", err
	}
	if p.Input.String("kind") == "directory" {
		return nil, "Folder created.", p.system().MakeDirectory(p, target)
	}
	return nil, "File created.", p.system().CreateFile(p, target)
}

func chmodFile(p *place) (*webauth.Response, string, error) {
	target, err := p.child("name")
	if err != nil {
		return nil, "", err
	}
	return nil, "Permissions updated.", p.system().Chmod(p, target, p.Input.String("mode"))
}

func renameFile(p *place) (*webauth.Response, string, error) {
	from, err := p.child("name")
	if err != nil {
		return nil, "", err
	}
	to, err := p.child("newName")
	if err != nil {
		return nil, "", err
	}
	return nil, "Renamed.", p.system().Rename(p, from, to)
}

func deleteFile(p *place) (*webauth.Response, string, error) {
	target, err := p.child("name")
	if err != nil {
		return nil, "", err
	}
	return nil, "Deleted.", p.system().Delete(p, target)
}

func readFile(p *place) (*webauth.Response, string, error) {
	if response, err := p.linkThroughHelper(); response != nil || err != nil {
		return response, "", err
	}
	target, err := p.child("name")
	if err != nil {
		return nil, "", err
	}
	content, err := p.system().Read(p, target)
	if err != nil {
		// PHP catches each RuntimeException. A refused path is not one of them.
		if _, refused := errors.AsType[containerfiles.UnsafePath](err); refused {
			return nil, "", err
		}
		if _, ok := fileReason(err); !ok {
			return nil, "", err
		}
		response, err := webresource.Error(p.Context, "Can't edit this file - it's binary or larger than 5 MB. Download it instead.")
		return response, "", err
	}
	if !utf8.ValidString(content) {
		response, err := webresource.Error(p.Context, "Malformed UTF-8 characters, possibly incorrectly encoded")
		return response, "", err
	}
	name := p.Input.String("name")
	response, err := p.JSON(http.StatusOK, inertia.P("editor", inertia.P("path", target, "name", name, "content", content, "language", containerfiles.Language(name))))
	return response, "", err
}

func writeFile(p *place) (*webauth.Response, string, error) {
	target, err := p.child("name")
	if err != nil {
		return nil, "", err
	}
	return nil, "Saved.", p.system().Write(p, target, p.Input.String("content"), remote.ConfigFromEnv().StorageDir)
}

func uploadFile(p *place) (*webauth.Response, string, error) {
	upload := p.Files["upload"]
	name, err := containerfiles.UploadName(upload.Name)
	if err != nil {
		return nil, "", err
	}
	target, err := containerfiles.ChildPath(p.path, name)
	if err != nil {
		return nil, "", err
	}
	return nil, "Uploaded.", p.system().Upload(p, upload.Path, target)
}

// checkedUpload validates the file before anything else, as PHP does.
func checkedUpload(next webauth.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		upload, found := c.Files["upload"]
		switch {
		case !found && c.Input["upload"] != nil:
			return nil, webauth.Fail("upload", "The upload field must be a file.")
		case !found:
			return nil, webauth.Fail("upload", "The upload field is required.")
		case upload.Size > maxUpload*1024:
			return nil, webauth.Fail("upload", fmt.Sprintf("The upload field must not be greater than %d kilobytes.", maxUpload))
		}
		return next(c)
	}
}

const (
	downloadTime  = 60 * time.Second // FileBrowserDownloadController::TOKEN_TTL_SECONDS
	downloadSlots = 3                // FileDownloadStorageService::MAX_PENDING_PER_USER
	slotTime      = 7400 * time.Second
	maxS3Download = 5 * 1024 * 1024 * 1024
)

func (f *files) cache() (remote.RedisCache, error) { return cacheOf(f.Context) }

func cacheOf(c *webauth.Context) (remote.RedisCache, error) {
	cache, err := c.App.Write.Cache()
	if err != nil {
		return remote.RedisCache{}, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return redis, errors.New("the cache is not Redis")
	}
	return redis, nil
}

// downloadStorage is FileDownloadStorageService::configuredStorage(), or 0.
func downloadStorage(c *webauth.Context) (id int64, err error) {
	err = c.App.DB.QueryRowContext(c, `SELECT coalesce((SELECT s.id FROM s3_storages s JOIN instance_settings i ON i.file_download_s3_storage_id=s.id
 WHERE i.id=0 AND s.team_id=0 AND s.is_usable AND s.type='s3'),0)`).Scan(&id)
	return id, err
}

// reserve is FileDownloadStorageService::reserveDownload(). The job frees the slot.
func reserve(c *webauth.Context, cache remote.RedisCache, download string) (bool, error) {
	for slot := 1; slot <= downloadSlots; slot++ {
		release, ok, err := cache.LockAs(c, fmt.Sprintf("file-download-pending:%d:%d", c.User.ID, slot), download, slotTime)
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		allowed, _, err := c.Limit(fmt.Sprintf("file-browser-s3-download:%d", c.User.ID), 10, 3600)
		if err != nil || !allowed {
			return false, errors.Join(err, release())
		}
		return true, nil
	}
	return false, nil
}

func downloadFile(p *place) (*webauth.Response, string, error) {
	if response, err := p.linkThroughHelper(); response != nil || err != nil {
		return response, "", err
	}
	target, err := p.child("name")
	if err != nil {
		return nil, "", err
	}
	response, err := p.download(target, p.Input.String("name"))
	return response, "", err
}

// download is ResourceFileBrowser::prepareDownload().
func (p *place) download(target, name string) (*webauth.Response, error) {
	directory, size, err := p.system().DownloadInfo(p, target)
	if err != nil {
		return nil, err
	}
	what := "This file"
	if directory {
		what, name = "This folder", name+".tar.gz"
	}
	storage, err := downloadStorage(p.Context)
	if err != nil {
		return nil, err
	}
	limit := int64(containerfiles.MaxDownload)
	if storage != 0 {
		limit = maxS3Download
	}
	if size > limit {
		return webresource.Error(p.Context, what+" is larger than "+formatBytes(limit)+" and cannot be downloaded here. Use the terminal or a volume backup instead.")
	}
	cache, err := p.cache()
	if err != nil {
		return nil, err
	}
	if storage != 0 {
		id := databaseops.UUID()
		if ok, err := reserve(p.Context, cache, id); err != nil {
			return nil, err
		} else if !ok {
			return webresource.Error(p.Context, "Too many downloads are in progress. Wait for them to finish, then try again.")
		}
		err := p.App.Write.Queue.Push(p, handoff.Job{Class: `App\Jobs\PrepareFileDownloadJob`, Args: handoff.Args{"downloadId": id, "userId": p.User.ID,
			"serverId": p.server.ID, "container": p.container, "path": target, "isDir": directory, "downloadName": name, "s3StorageId": storage, "useHelper": p.helper}})
		if err != nil {
			return nil, err
		}
		return webresource.Toasts(p.Context, inertia.P("pending", id),
			webresource.Toast{Type: "info", Title: "Info", Text: webresource.E("Preparing " + name + ". The download starts when it is ready.")})
	}
	token := websession.Random(64)
	err = cache.PutValue(p, "file-browser-download:"+token, map[string]any{"user_id": p.User.ID, "resource_type": p.class, "resource_id": p.id,
		"server_id": p.server.ID, "container": p.container, "path": target, "name": name, "is_dir": directory, "use_helper": p.helper}, downloadTime)
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", p.RouteURL("project.files.download", "token", token)))
}

// finishedDownloads is FileBrowserController::downloads().
func finishedDownloads(c *webauth.Context) (*webauth.Response, error) {
	_, err := prepare(c, []apiwrite.FieldRules{apiwrite.F("ids", "required|array|max:20"), apiwrite.F("ids.*", "required|string|uuid")}, func(*files) error { return nil })
	if err != nil {
		return nil, err
	}
	cache, err := cacheOf(c)
	if err != nil {
		return nil, err
	}
	ids, _ := c.Form().Get("ids").([]any)
	finished := []inertia.Props{}
	for _, value := range ids {
		id := apiwrite.String(value)
		key := "file-browser-s3-download:" + id
		result, err := cache.GetValue(c, key)
		if err != nil {
			return nil, err
		}
		if result == nil {
			continue
		}
		if user, ok := result.Get("user_id").Integer(); !ok || user != c.User.ID {
			continue
		}
		if err := cache.Forget(c, key); err != nil {
			return nil, err
		}
		var url, message any
		if status, _ := result.Get("status").Str(); status == "ready" {
			url = textOrNil(result, "url")
		} else {
			message = textOrNil(result, "message")
		}
		finished = append(finished, inertia.P("id", id, "url", url, "message", message))
	}
	return c.JSON(http.StatusOK, inertia.P("finished", finished))
}

// streamFile is FileBrowserDownloadController: a link that works once, for the user who made it.
func streamFile(c *webauth.Context) (*webauth.Response, error) {
	cache, err := cacheOf(c)
	if err != nil {
		return nil, err
	}
	d, err := cache.PullValue(c, "file-browser-download:"+c.Params["token"])
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, webauth.NotFound
	}
	if user, ok := d.Get("user_id").Integer(); !ok || user != c.User.ID {
		return nil, webauth.NotFound
	}
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	class, _ := d.Get("resource_type").Str()
	resource, _ := d.Get("resource_id").Integer()
	if err := c.Write(func(u *apiwrite.Unit) error {
		p, err := webresource.OpenModel(c, u, class, resource)
		if err != nil {
			return err
		}
		if p.TeamID != c.Team.ID {
			return webauth.Forbidden
		}
		return nil
	}); err != nil {
		return nil, err
	}
	id, _ := d.Get("server_id").Integer()
	server, err := remote.LoadServer(c, c.App.DB, id)
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil, webauth.Missing("Server")
	}
	if err != nil {
		return nil, err
	}
	system := &containerfiles.Filesystem{Remote: c.App.Write.Remote, Server: server}
	system.Container, _ = d.Get("container").Str()
	system.Helper = d.Get("use_helper").Truthy()
	if system.Image, err = dockerconf.HelperImage(c, c.App.DB, os.Getenv("COOLIFY_ROOT")); err != nil {
		return nil, err
	}
	path, _ := d.Get("path").Str()
	name, _ := d.Get("name").Str()
	directory := d.Get("is_dir").Truthy()
	response := webauth.Download("application/octet-stream", attachment(name), -1, func(w io.Writer) error {
		return system.Stream(c, path, directory, w)
	})
	response.Header.Set("X-Accel-Buffering", "no")
	return response, nil
}

func textOrNil(result *phpserialize.Value, key string) any {
	if text, ok := result.Get(key).Str(); ok {
		return text
	}
	return nil
}

// attachment is the header of streamDownload().
func attachment(name string) string {
	fallback := strings.ReplaceAll(php.ASCII(name), "%", "")
	if fallback == "" {
		fallback = name
	}
	header := "attachment; filename=" + fallback
	if !plainName.MatchString(fallback) {
		header = `attachment; filename="` + strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(fallback) + `"`
	}
	if fallback != name {
		header += "; filename*=utf-8''" + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
	}
	return header
}

var plainName = regexp.MustCompile("^(?i)[a-z0-9!#$%&'*.^_`|~-]+$")

var fileName = []apiwrite.FieldRules{apiwrite.F("name", "required|string|max:255")}

func init() {
	named := func(more ...apiwrite.FieldRules) []apiwrite.FieldRules {
		return append(slices.Clone(fileName), more...)
	}
	fileHandlers = map[string]webauth.Handler{
		"load":      loadFiles,
		"list":      fileAction([]apiwrite.FieldRules{apiwrite.F("name", "nullable|string|max:255")}, listFiles),
		"create":    fileAction(named(apiwrite.F("kind", "required|string|in:file,directory")), createFile),
		"chmod":     fileAction(named(apiwrite.F("mode", "required|string|max:8")), chmodFile),
		"rename":    fileAction(named(apiwrite.F("newName", "required|string|max:255")), renameFile),
		"delete":    fileAction(fileName, deleteFile),
		"read":      fileAction(fileName, readFile),
		"write":     fileAction(named(apiwrite.F("content", "present|nullable|string")), writeFile),
		"upload":    checkedUpload(fileAction(nil, uploadFile)),
		"download":  fileAction(fileName, downloadFile),
		"downloads": finishedDownloads,
	}
}

var fileHandlers map[string]webauth.Handler

func registerFiles(app *webauth.App) {
	for _, kind := range webresource.Every {
		app.Handle("project."+kind+".files", webresource.Action("", filesPage))
		for name, handler := range fileHandlers {
			if name == "upload" {
				// The file and the other fields of the form.
				app.HandleUpload("project."+kind+".files.upload", maxUpload*1024+1<<20, handler)
				continue
			}
			app.Handle("project."+kind+".files."+name, handler)
		}
	}
	app.Handle("project.files.download", streamFile)
}
