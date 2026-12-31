package clusterapps

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/containerfiles"
	"app/internal/inertia"
	"app/internal/nodefiles"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webdownload"
	"app/internal/workload"
	"app/models"
)

const ClusterFileMaxUpload = 256000

var clusterFileContainerName = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z`)

// files is ClusterFilesSection::props().
func (p *page) files() (inertia.Props, error) {
	if err := clusterFilesAllowed(p); err != nil {
		return nil, err
	}
	urls := inertia.Props{}
	for _, name := range []string{"load", "list", "create", "chmod", "rename", "delete", "read", "write", "upload", "download", "downloads"} {
		urls = append(urls, inertia.Prop{Name: name, Value: p.link(filesRoute + "." + name)})
	}
	return inertia.P("files", inertia.P(
		"containerRunning", p.workload.DesiredState == workload.Running,
		"maxUploadKilobytes", ClusterFileMaxUpload,
		"editorLimit", inertia.P("bytes", int64(nodefiles.MaxWriteSize), "label", resourcepage.FormatBytes(nodefiles.MaxWriteSize)),
		"urls", urls,
	)), nil
}

// clusterFilesAllowed checks nodesEnabled(), canAccessTerminal and update for a page or an endpoint.
func clusterFilesAllowed(p *page) error {
	enabled, err := clusternode.Enabled(p.unit.Ctx)
	if err != nil {
		return err
	}
	if !enabled {
		return webauth.NotFound
	}
	if p.Team == nil || !p.Team.Admin() {
		return &webauth.Abort{Status: http.StatusForbidden, Message: "Access to terminal functionality is restricted to team administrators"}
	}
	if err := p.need(clusternode.Write); err != nil {
		return err
	}
	if p.Team.ID != p.workload.TeamID {
		return webauth.Forbidden
	}
	return nil
}

// openClusterFiles loads the application of a file route and checks the access. It ends before a command runs.
func openClusterFiles(c *webauth.Context) (p *page, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		p, err = open(c, u, c.Params["workload_uuid"])
		if err != nil {
			return err
		}
		if !p.owns(c.Params) {
			return webauth.Missing("NodeWorkload")
		}
		return clusterFilesAllowed(p)
	})
	return p, err
}

type clusterFileContainer struct {
	key, container string
	node           *models.Node
}

// clusterFileContainers are the running containers of a workload on reachable Nodes, keyed by node UUID and container.
func clusterFileContainers(ctx context.Context, w *models.NodeWorkload) ([]clusterFileContainer, error) {
	running, err := workload.RunningContainers(ctx, w)
	if err != nil {
		return nil, err
	}
	out := []clusterFileContainer{}
	for _, container := range running {
		if !container.Node.IsReachable || !container.Node.IsUsable || !clusterFileContainerName.MatchString(container.Container) {
			continue
		}
		out = append(out, clusterFileContainer{key: container.Node.UUID + ":" + container.Container, container: container.Container, node: container.Node})
	}
	return out, nil
}

// clusterStopped is the state of an application without a running container.
func clusterStopped() inertia.Props {
	return inertia.P("containerRunning", false, "containers", []string{}, "containerLabels", map[string]string{}, "container", nil,
		"path", "", "breadcrumbs", []any{}, "useHelper", false, "shellUnavailable", false, "helperError", nil, "entries", []any{})
}

func clusterFileReason(err error) string {
	if message, ok := resourcepage.Reason(err); ok {
		return message
	}
	return err.Error()
}

func clusterFileError(c *webauth.Context, err error, data ...any) (*webauth.Response, error) {
	return resources.Toasts(c, inertia.P(data...), resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(clusterFileReason(err))})
}

// clusterFileRequest is one file action after the access check, outside any transaction.
type clusterFileRequest struct {
	c          *webauth.Context
	page       *page
	input      anyInput
	containers []clusterFileContainer
	target     clusterFileContainer
	fs         *nodefiles.Filesystem
	path       string
	hasPath    bool
	useHelper  bool
}

// anyInput gives the accessors of the request input that file actions use.
type anyInput interface {
	String(name string) string
	Bool(name string) bool
}

func (r *clusterFileRequest) state() (inertia.Props, error) {
	entries, unavailable, err := r.fs.Browse(r.c, r.path)
	if err != nil {
		return nil, err
	}
	labels := map[string]string{}
	keys := make([]string, len(r.containers))
	for i, container := range r.containers {
		keys[i] = container.key
		labels[container.key] = container.container + " · " + container.node.Name
	}
	listed := []inertia.Props{}
	for _, entry := range entries {
		size, modified := "-", "-"
		if entry.Type != "dir" {
			size = resourcepage.FormatBytes(entry.Size)
		}
		if entry.Modified != 0 {
			modified = time.Unix(entry.Modified, 0).UTC().Format(time.DateTime)
		}
		listed = append(listed, inertia.P("name", entry.Name, "type", entry.Type, "size", entry.Size, "mtime", entry.Modified,
			"perms", entry.Perms, "owner", entry.Owner, "group", entry.Group, "sizeLabel", size, "mtimeLabel", modified))
	}
	var hint any
	if unavailable {
		hint = "The container has no shell (sh) or no find and stat commands."
	}
	return inertia.P("containerRunning", true, "containers", keys, "containerLabels", labels, "container", r.target.key, "path", r.path,
		"breadcrumbs", containerfiles.Breadcrumbs(r.path), "useHelper", r.useHelper, "shellUnavailable", unavailable,
		"helperError", hint, "entries", listed), nil
}

func clusterFileFields(list bool) []apiwrite.FieldRules {
	path := "required"
	if list {
		path = "nullable"
	}
	return []apiwrite.FieldRules{
		apiwrite.F("container", "required", "string", "max:255"),
		apiwrite.F("path", path, "string", "starts_with:/", "max:4096", `not_regex:/\x00/`),
		apiwrite.F("useHelper", "boolean"),
	}
}

type clusterFileActionFunc func(r *clusterFileRequest) (*webauth.Response, string, error)

// clusterFileAction validates the own fields, opens the application, validates the shared fields, and runs fn outside
// the transaction. A failure after the access check is an error toast, as in FileBrowserController::run().
func clusterFileAction(own []apiwrite.FieldRules, list bool, fn clusterFileActionFunc) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		if len(own) > 0 {
			if errs := c.Form().Validate(nil, own...); errs.Any() {
				return nil, webauth.Errors(errs)
			}
		}
		var p *page
		err := c.Write(func(u *apiwrite.Unit) error {
			loaded, err := open(c, u, c.Params["workload_uuid"])
			if err != nil {
				return err
			}
			if !loaded.owns(c.Params) {
				return webauth.Missing("NodeWorkload")
			}
			if err := clusterFilesAllowed(loaded); err != nil {
				return err
			}
			if errs := c.Form().Validate(nil, clusterFileFields(list)...); errs.Any() {
				return webauth.Errors(errs)
			}
			p = loaded
			return nil
		})
		if err != nil {
			return nil, err
		}
		r := &clusterFileRequest{c: c, page: p, input: c.Input}
		if p.workload.DesiredState == workload.Running {
			containers, err := clusterFileContainers(c, p.workload)
			if err != nil {
				return clusterFileError(c, err)
			}
			r.containers = containers
		}
		wanted := c.Input.String("container")
		found := false
		for _, container := range r.containers {
			if container.key == wanted {
				r.target, found = container, true
				break
			}
		}
		if !found {
			response, err := resources.Toasts(c, clusterStopped(), resources.Toast{Type: "error", Title: "Error", Text: "Container is not running."})
			if err == nil {
				response.Status = http.StatusConflict
			}
			return response, err
		}
		r.fs = &nodefiles.Filesystem{Node: r.target.node, Container: r.target.container, Now: c.App.Now}
		if value := c.Input["path"]; value != nil {
			r.hasPath = true
			r.path = apiwrite.String(value)
			if r.path != "/" {
				r.path = strings.TrimRight(r.path, "/")
			}
		}
		r.useHelper = c.Input.Bool("useHelper")
		response, message, err := fn(r)
		if response != nil {
			return response, nil
		}
		if err != nil {
			return clusterFileError(c, err)
		}
		state, err := r.state()
		if err != nil {
			return clusterFileError(c, err)
		}
		if message == "" {
			return c.JSON(http.StatusOK, inertia.P("state", state))
		}
		return resources.Toasts(c, inertia.P("state", state), resources.Toast{Type: "success", Title: "Success", Text: phpvalue.EscapeHTML(message)})
	}
}

// linkThroughHelper is FileBrowserController::isHelperSymlink(): the helper resolves absolute symlinks in its own file system.
func linkThroughHelper(r *clusterFileRequest) error {
	if !r.useHelper {
		return nil
	}
	name := r.input.String("name")
	entries, _, err := r.fs.Browse(r.c, r.path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name == name && entry.Type == "symlink" {
			return errors.New("Symlinks cannot be opened in a container without a shell. Open the target path instead.")
		}
	}
	return nil
}

// LoadClusterFiles is FileBrowserController::load().
func LoadClusterFiles(c *webauth.Context) (*webauth.Response, error) {
	p, err := openClusterFiles(c)
	if err != nil {
		return nil, err
	}
	state, err := func() (inertia.Props, error) {
		if p.workload.DesiredState != workload.Running {
			return clusterStopped(), nil
		}
		containers, err := clusterFileContainers(c, p.workload)
		if err != nil {
			return nil, err
		}
		if len(containers) == 0 {
			return clusterStopped(), nil
		}
		first := containers[0]
		fs := &nodefiles.Filesystem{Node: first.node, Container: first.container, Now: c.App.Now}
		root, err := fs.DefaultRoot(c)
		if err != nil {
			return nil, err
		}
		r := &clusterFileRequest{c: c, page: p, input: c.Input, containers: containers, target: first, fs: fs, path: root}
		return r.state()
	}()
	if err != nil {
		return clusterFileError(c, err, "loadFailed", true)
	}
	return c.JSON(http.StatusOK, inertia.P("state", state))
}

var clusterFileNamed = []apiwrite.FieldRules{apiwrite.F("name", "required", "string", "max:255")}

func namedClusterFileFields(extra ...apiwrite.FieldRules) []apiwrite.FieldRules {
	return append(append([]apiwrite.FieldRules{}, clusterFileNamed...), extra...)
}

// ListClusterFiles is FileBrowserController::list().
var ListClusterFiles = clusterFileAction([]apiwrite.FieldRules{apiwrite.F("name", "nullable", "string", "max:255")}, true, func(r *clusterFileRequest) (*webauth.Response, string, error) {
	if !r.hasPath {
		r.useHelper = false
		root, err := r.fs.DefaultRoot(r.c)
		if err != nil {
			return nil, "", err
		}
		r.path = root
		return nil, "", nil
	}
	if name := r.input.String("name"); name != "" {
		if err := linkThroughHelper(r); err != nil {
			return nil, "", err
		}
		target, err := containerfiles.ChildPath(r.path, name)
		if err != nil {
			return nil, "", err
		}
		r.path = target
	}
	return nil, "", nil
})

// CreateClusterFile is FileBrowserController::create().
var CreateClusterFile = clusterFileAction(namedClusterFileFields(apiwrite.F("kind", "required", "string", "in:file,directory")), false, func(r *clusterFileRequest) (*webauth.Response, string, error) {
	target, err := containerfiles.ChildPath(r.path, r.input.String("name"))
	if err != nil {
		return nil, "", err
	}
	if r.input.String("kind") == "directory" {
		return nil, "Folder created.", r.fs.MakeDirectory(r.c, target)
	}
	return nil, "File created.", r.fs.CreateFile(r.c, target)
})

// ChmodClusterFile is FileBrowserController::chmod().
var ChmodClusterFile = clusterFileAction(namedClusterFileFields(apiwrite.F("mode", "required", "string", "max:8")), false, func(r *clusterFileRequest) (*webauth.Response, string, error) {
	target, err := containerfiles.ChildPath(r.path, r.input.String("name"))
	if err != nil {
		return nil, "", err
	}
	return nil, "Permissions updated.", r.fs.Chmod(r.c, target, r.input.String("mode"))
})

// RenameClusterFile is FileBrowserController::rename().
var RenameClusterFile = clusterFileAction(namedClusterFileFields(apiwrite.F("newName", "required", "string", "max:255")), false, func(r *clusterFileRequest) (*webauth.Response, string, error) {
	from, err := containerfiles.ChildPath(r.path, r.input.String("name"))
	if err != nil {
		return nil, "", err
	}
	to, err := containerfiles.ChildPath(r.path, r.input.String("newName"))
	if err != nil {
		return nil, "", err
	}
	return nil, "Renamed.", r.fs.Rename(r.c, from, to)
})

// DeleteClusterFile is FileBrowserController::delete().
var DeleteClusterFile = clusterFileAction(clusterFileNamed, false, func(r *clusterFileRequest) (*webauth.Response, string, error) {
	target, err := containerfiles.ChildPath(r.path, r.input.String("name"))
	if err != nil {
		return nil, "", err
	}
	return nil, "Deleted.", r.fs.Delete(r.c, target)
})

// ReadClusterFile is FileBrowserController::read().
var ReadClusterFile = clusterFileAction(clusterFileNamed, false, func(r *clusterFileRequest) (*webauth.Response, string, error) {
	if err := linkThroughHelper(r); err != nil {
		return nil, "", err
	}
	target, err := containerfiles.ChildPath(r.path, r.input.String("name"))
	if err != nil {
		return nil, "", err
	}
	content, err := r.fs.Read(r.c, target)
	if err != nil {
		if _, unsafe := errors.AsType[*nodefiles.UnsafePath](err); unsafe {
			return nil, "", err
		}
		return nil, "", errors.New("Can't edit this file - it's binary or larger than " + resourcepage.FormatBytes(nodefiles.MaxWriteSize) + ". Download it instead.")
	}
	if !utf8.ValidString(content) {
		return nil, "", errors.New("Malformed UTF-8 characters, possibly incorrectly encoded")
	}
	name := r.input.String("name")
	response, err := r.c.JSON(http.StatusOK, inertia.P("editor", inertia.P("path", target, "name", name, "content", content, "language", containerfiles.Language(name))))
	return response, "", err
})

// WriteClusterFile is FileBrowserController::write().
var WriteClusterFile = clusterFileAction(namedClusterFileFields(apiwrite.F("content", "present", "nullable", "string")), false, func(r *clusterFileRequest) (*webauth.Response, string, error) {
	target, err := containerfiles.ChildPath(r.path, r.input.String("name"))
	if err != nil {
		return nil, "", err
	}
	return nil, "Saved.", r.fs.Write(r.c, target, r.input.String("content"))
})

// UploadClusterFile is FileBrowserController::upload().
var UploadClusterFile = checkedClusterUpload(clusterFileAction(nil, false, func(r *clusterFileRequest) (*webauth.Response, string, error) {
	upload := r.c.Files["upload"]
	name, err := containerfiles.UploadName(upload.Name)
	if err != nil {
		return nil, "", err
	}
	target, err := containerfiles.ChildPath(r.path, name)
	if err != nil {
		return nil, "", err
	}
	return nil, "Uploaded.", r.fs.Upload(r.c, upload.Path, target)
}))

// checkedClusterUpload validates the file before anything else, as PHP does.
func checkedClusterUpload(next webauth.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		upload, found := c.Files["upload"]
		switch {
		case !found && c.Input["upload"] != nil:
			return nil, webauth.Fail("upload", "The upload field must be a file.")
		case !found:
			return nil, webauth.Fail("upload", "The upload field is required.")
		case upload.Size > ClusterFileMaxUpload*1024:
			return nil, webauth.Fail("upload", fmt.Sprintf("The upload field must not be greater than %d kilobytes.", ClusterFileMaxUpload))
		}
		return next(c)
	}
}

// DownloadClusterFile is FileBrowserController::download().
var DownloadClusterFile = clusterFileAction(clusterFileNamed, false, func(r *clusterFileRequest) (*webauth.Response, string, error) {
	if err := linkThroughHelper(r); err != nil {
		return nil, "", err
	}
	target, err := containerfiles.ChildPath(r.path, r.input.String("name"))
	if err != nil {
		return nil, "", err
	}
	directory, size, err := r.fs.DownloadInfo(r.c, target)
	if err != nil {
		return nil, "", err
	}
	if size > nodefiles.MaxDownloadSize {
		what := "This file"
		if directory {
			what = "This folder"
		}
		return nil, "", errors.New(what + " is larger than " + resourcepage.FormatBytes(nodefiles.MaxDownloadSize) + ". Cluster containers allow downloads up to this size. Use the terminal or a volume backup instead.")
	}
	content, err := r.fs.DownloadFromNode(r.c, target, directory)
	if err != nil {
		return nil, "", err
	}
	name := r.input.String("name")
	if directory {
		name += ".tar.gz"
	}
	response, err := r.c.JSON(http.StatusOK, inertia.P("file", inertia.P("name", name, "content", base64.StdEncoding.EncodeToString(content))))
	return response, "", err
})

// ClusterFileDownloads is FileBrowserController::downloads(): the S3 downloads that are ready for this user.
func ClusterFileDownloads(c *webauth.Context) (*webauth.Response, error) {
	if _, err := openClusterFiles(c); err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("ids", "required|array|max:20"), apiwrite.F("ids.*", "required|string|uuid")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	cache, err := webdownload.Cache(c)
	if err != nil {
		return nil, err
	}
	ids, _ := in.Get("ids").([]any)
	finished := []inertia.Props{}
	for _, value := range ids {
		id := apiwrite.String(value)
		result, err := cache.GetValue(c, "file-browser-s3-download:"+id)
		if err != nil {
			return nil, err
		}
		if result == nil {
			continue
		}
		if user, ok := result.Get("user_id").Integer(); !ok || user != c.User.ID {
			continue
		}
		if err := cache.Forget(c, "file-browser-s3-download:"+id); err != nil {
			return nil, err
		}
		var url, message any
		if status, _ := result.Get("status").Str(); status == "ready" {
			url = webdownload.TextOrNil(result, "url")
		} else {
			message = webdownload.TextOrNil(result, "message")
		}
		finished = append(finished, inertia.P("id", id, "url", url, "message", message))
	}
	return c.JSON(http.StatusOK, inertia.P("finished", finished))
}
