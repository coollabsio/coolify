// Package webstorage serves the storage pages: the list with the form for a new storage, and the pages of one storage.
package webstorage

import (
	"net/url"
	"strconv"
	"strings"

	"app/internal/apikeys"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/storageprobe"
	"app/internal/webauth"
	"app/internal/webform"
)

// pages are what the handlers need from the process.
type pages struct {
	jobs func(*webauth.Context) *live.Deps
}

// Register adds the routes to the app. jobs gives the dependencies for the email of a failed connection test.
func Register(app *webauth.App, jobs func(*webauth.Context) *live.Deps) {
	p := pages{jobs}
	app.Handle("storage.index", func(c *webauth.Context) (*webauth.Response, error) { return list(c, false) })
	app.Handle("storage.store", p.store)
	for _, section := range sections {
		app.Handle(section.route, func(c *webauth.Context) (*webauth.Response, error) { return section.show(c) })
	}
	app.Handle("storage.update", p.update)
	app.Handle("storage.destroy", destroy)
	app.Handle("storage.test-connection", p.testConnection)
	app.Handle("storage.reset-host-key", resetHostKey)
	app.Handle("storage.backups.move", moveBackup)
	app.Handle("storage.backups.remove", removeBackup)
}

// virtualHosted is S3Storage::VIRTUAL_HOSTED_STYLE_HOST_SUFFIXES.
var virtualHosted = []string{"aliyuncs.com", "myqcloud.com", "volces.com", "bytepluses.com"}

var types = []string{"s3", "sftp", "ftps", "webdav"}

func defaultPort(kind string) any {
	switch kind {
	case "sftp":
		return 22
	case "ftps":
		return 21
	}
	return nil
}

func isServer(kind string) bool { return defaultPort(kind) != nil }

func list(c *webauth.Context, withKeys bool) (*webauth.Response, error) {
	storages := []inertia.Props{}
	err := c.Write(func(u *apiwrite.Unit) error {
		records, err := u.List("s3_storage", "name", "team_id=$1", c.Team.ID)
		for _, storage := range records {
			description := storage.Get("description")
			if !apiwrite.Bool(description) {
				description = "S3-compatible storage"
				if kind := storage.Text("type"); kind != "s3" {
					description = storageprobe.Label(kind) + " storage"
				}
			}
			storages = append(storages, inertia.P("uuid", storage.UUID(), "name", storage.Get("name"), "description", description,
				"isUsable", apiwrite.Bool(storage.Get("is_usable")), "url", c.Path("storage.show", "storage_uuid", storage.UUID())))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	var create any
	keys := func() (any, error) { return []inertia.Props{}, nil }
	if c.Team.Admin() {
		create = createProps(c)
		keys = func() (any, error) { return privateKeys(c) }
	}
	var options any = inertia.Optional(keys)
	if withKeys {
		if options, err = keys(); err != nil {
			return nil, err
		}
	}
	return c.Render("Storage/Index", inertia.P("title", "Storages | Coolify", "storages", storages, "canCreate", c.Team.Admin(), "create", create, "privateKeys", options))
}

func createProps(c *webauth.Context) inertia.Props {
	options := []inertia.Props{}
	for _, kind := range types {
		options = append(options, inertia.P("value", kind, "label", storageprobe.Label(kind)))
	}
	return inertia.P("url", c.RouteURL("storage.store"), "teamId", c.Team.ID, "types", options, "virtualHostedStyleHostSuffixes", virtualHosted)
}

// privateKeys are the keys that an SFTP storage of the team can use.
func privateKeys(c *webauth.Context) ([]inertia.Props, error) {
	options := []inertia.Props{}
	err := c.Write(func(u *apiwrite.Unit) error {
		keys, err := u.List("private_key", "name", "team_id=$1 AND NOT is_git_related", c.Team.ID)
		for _, key := range keys {
			options = append(options, inertia.P("value", key.ID(), "label", key.Get("name"), "publicKey", apikeys.PublicKey(key.Text("private_key"))))
		}
		return err
	})
	return options, err
}

// store is CreateS3Storage. PHP answers a failed form with the page itself, because a redirect can lose the toast.
func (p pages) store(c *webauth.Context) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	in := c.Form()
	if apiwrite.Int(in.Get("teamId")) != c.Team.ID {
		return failed(c, "You switched to another team after this page was opened. Nothing was created. Reload the page and try again.", false)
	}
	kind := in.Text("type")
	if storageprobe.Label(kind) == "" {
		kind = "s3"
	}
	uuid, failure, tested := "", "", false
	err := c.Write(func(u *apiwrite.Unit) error {
		values := newValues(in, kind)
		if errs := checkNew(c, u, kind, values); errs.Any() {
			failure = errs.Summary()
			return nil
		}
		storage, err := newStorage(u, c.Team.ID, kind, values)
		if err != nil {
			return err
		}
		if failure, err = storageprobe.Check(u, p.jobs(c), c.RouteURL("settings.advanced"), storage); err != nil || failure != "" {
			tested = true
			return err
		}
		if err := u.Save(storage); err != nil {
			return err
		}
		uuid = storage.UUID()
		return nil
	})
	switch {
	case err != nil:
		return nil, err
	case failure != "":
		return failed(c, withSettingsLink(c, failure), tested && kind != "s3")
	case c.WantsJSON():
		return c.JSON(200, inertia.P("redirect", c.Path("storage.show", "storage_uuid", uuid)))
	}
	return c.Redirect(c.RouteURL("storage.show", "storage_uuid", uuid)), nil
}

func failed(c *webauth.Context, html string, resetS3Fields bool) (*webauth.Response, error) {
	const title = "Failed to create storage."
	if c.WantsJSON() {
		return c.JSON(422, inertia.P("toast", inertia.P("type", "error", "title", title, "description", html), "resetS3Fields", resetS3Fields))
	}
	webform.TitledToast(c, "error", title, html)
	if resetS3Fields {
		c.Flash("resetS3Fields", true)
	}
	c.RenderAs(c.Path("storage.index"))
	return list(c, true)
}

// withSettingsLink is CreateS3Storage::errorDescription(): the address of the instance settings becomes a link.
func withSettingsLink(c *webauth.Context, message string) string {
	settings := webform.Escape(c.RouteURL("settings.advanced") + "#endpoint-section")
	return strings.ReplaceAll(webform.Escape(message), settings, `<a class="font-medium underline" href="`+settings+`">Set them here.</a>`)
}

// parts are the text fields of an address in a form.
func parts(value any, names ...string) map[string]string {
	fields, _ := value.(*apiwrite.Map)
	out := map[string]string{}
	for _, name := range names {
		out[name] = scalar(fields.Get(name))
	}
	return out
}

// scalar is the text of a scalar, and "" for a list or null.
func scalar(value any) string {
	switch value.(type) {
	case nil, []any, *apiwrite.Map:
		return ""
	}
	return apiwrite.String(value)
}

// composeURL is DomainUrlParts::compose().
func composeURL(parts map[string]string) string {
	scheme, port, path := "https", phpvalue.Trim(parts["port"]), phpvalue.Trim(parts["path"])
	if lower(phpvalue.Trim(parts["scheme"])) == "http" {
		scheme = "http"
	}
	if path != "" && !strings.ContainsRune("/?#", rune(path[0])) {
		path = "/" + path
	}
	if port != "" {
		port = ":" + port
	}
	return scheme + "://" + phpvalue.Trim(parts["host"]) + port + path
}

// splitURL is DomainUrlParts::split().
func splitURL(address string) inertia.Props {
	parsed, ok := phpvalue.ParseURL(address)
	if webform.Blank(address) || !ok || webform.Blank(parsed.Host) {
		return inertia.P("scheme", "https", "host", "", "port", "", "path", "")
	}
	scheme, path := lower(parsed.Scheme), parsed.Path
	if scheme != "http" {
		scheme = "https"
	}
	if parsed.HasQuery {
		path += "?" + parsed.Query
	}
	if _, fragment, found := strings.Cut(address, "#"); found {
		path += "#" + fragment
	}
	return inertia.P("scheme", scheme, "host", parsed.Host, "port", port(parsed), "path", path)
}

func port(parsed phpvalue.URL) string {
	if !parsed.HasPort {
		return ""
	}
	return strconv.Itoa(parsed.Port)
}

// serverEndpoint is S3Storage::serverEndpoint().
func serverEndpoint(kind string, parts map[string]string) string {
	host, port := phpvalue.Trim(parts["host"]), phpvalue.Trim(parts["port"])
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	if port != "" {
		port = ":" + port
	}
	path := ""
	for segment := range strings.SplitSeq(phpvalue.Trim(parts["path"]), "/") {
		if segment != "" {
			path += "/" + strings.ReplaceAll(url.QueryEscape(segment), "+", "%20")
		}
	}
	return kind + "://" + host + port + path
}

// splitServer is S3Storage::splitServerEndpoint().
func splitServer(endpoint string) inertia.Props {
	parsed, _ := phpvalue.ParseURL(endpoint)
	return inertia.P("host", strings.Trim(parsed.Host, "[]"), "port", port(parsed), "path", strings.Trim(storageprobe.EndpointPath(endpoint), "/"))
}

// lower is strtolower(), which changes only ASCII letters.
func lower(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
}
