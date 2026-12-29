package s3storages

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/storageprobe"
	"app/internal/webauth"
	"app/internal/webform"
	"app/internal/webshell"
	"app/models"
)

type section struct{ name, label, route, icon string }

var sections = []section{
	{"general", "General", "storage.show", "settings"}, {"resources", "Resources", "storage.resources", "grid"}, {"danger", "Danger Zone", "storage.danger", "danger"},
}

// Show is the page of a storage with its form.
func Show(c *webauth.Context) (*webauth.Response, error) { return sections[0].show(c) }

// Resources lists the backup schedules that use a storage.
func Resources(c *webauth.Context) (*webauth.Response, error) { return sections[1].show(c) }

// Danger is the page to delete a storage.
func Danger(c *webauth.Context) (*webauth.Response, error) { return sections[2].show(c) }

// open runs fn with a storage of the session team. Its members can see the storage, and its admins can change it.
func open(c *webauth.Context, fn func(u *apiwrite.Unit, storage *models.S3Storage) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		storage, err := models.LoadOwned[models.S3Storage](u.Ctx, c.Team.ID, "uuid=$2", c.Params["storage_uuid"])
		if err != nil {
			return err
		}
		if storage == nil {
			return webauth.NotFound
		}
		return fn(u, storage)
	})
}

// openToChange is open for an action that needs the update policy.
func openToChange(c *webauth.Context, fn func(u *apiwrite.Unit, storage *models.S3Storage) error) error {
	return open(c, func(u *apiwrite.Unit, storage *models.S3Storage) error {
		if !c.Team.Admin() {
			return webauth.Forbidden
		}
		return fn(u, storage)
	})
}

func (s section) show(c *webauth.Context) (*webauth.Response, error) {
	var storage *models.S3Storage
	var props inertia.Props
	err := open(c, func(u *apiwrite.Unit, opened *models.S3Storage) (err error) {
		storage = opened
		switch s.name {
		case "resources":
			var schedules inertia.Props
			schedules, err = backupSchedules(c, u, storage)
			props = inertia.P("resources", schedules)
		case "danger":
			var count int
			err = u.Tx.QueryRowContext(u.Ctx, "SELECT (SELECT count(*) FROM scheduled_database_backups b WHERE "+database.uses+") + (SELECT count(*) FROM scheduled_volume_backups b WHERE "+volume.uses+")", storage.ID).Scan(&count)
			props = inertia.P("backupCount", count)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	uuid, kind := storage.UUID, storage.Type
	menu, links := []inertia.Props{}, []webform.Link{}
	for _, item := range sections {
		menu = append(menu, inertia.P("label", item.label, "href", c.RouteURL(item.route, "storage_uuid", uuid), "icon", item.icon, "active", item == s))
		links = append(links, webform.Link{Label: item.label, Route: item.route})
	}
	search, err := webform.SearchItems(c, "S3 storage", links, "storage_uuid", uuid)
	if err != nil {
		return nil, err
	}
	var subtitle any = "S3-compatible backup destination"
	if description := phpvalue.OrEmpty(storage.Description); !apiwrite.Blank(description) {
		subtitle = description
	}
	title := phpvalue.Limit(storage.Name, 20)
	if title != storage.Name {
		title += "..."
	}
	admin := c.Team.Admin()
	path := func(route string) string { return c.Path("storage."+route, "storage_uuid", uuid) }
	page := inertia.P("title", title+" | Storage | Coolify", "section", s.name,
		"layout", inertia.P("name", storage.Name, "subtitle", subtitle, "menu", menu, "searchItems", search),
		"navContext", []inertia.Props{inertia.P("depth", 0, "label", "Storage", "backTitle", "Back to Integrations", "name", storage.Name)},
		"storage", inertia.P("uuid", uuid, "name", storage.Name, "type", kind, "typeLabel", storageprobe.Label(kind), "isS3", kind == "s3", "defaultPort", defaultPort(kind)),
		"can", inertia.P("update", admin, "delete", admin, "validateConnection", admin),
		"urls", inertia.P("update", path("update"), "testConnection", path("test-connection"), "resetHostKey", path("reset-host-key"), "moveBackup", path("backups.move"),
			"removeBackup", path("backups.remove"), "delete", path("destroy")))
	if s.name == "general" {
		keys := []inertia.Props{}
		if admin && kind == "sftp" {
			if keys, err = privateKeys(c); err != nil {
				return nil, err
			}
		}
		props = inertia.P("form", formState(c, storage), "hostKey", hostKey(storage), "virtualHostedStyleHostSuffixes", virtualHosted, "privateKeys", keys)
	}
	return c.Render("Storage/Show", append(page, props...))
}

// acceptsPathStyle is S3Storage::detectPathStyleEndpoint().
func acceptsPathStyle(endpoint string) bool {
	parsed, _ := phpvalue.ParseURL(endpoint)
	host := phpvalue.ASCIILower(parsed.Host)
	for _, suffix := range virtualHosted {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return false
		}
	}
	return true
}

func formState(c *webauth.Context, storage *models.S3Storage) inertia.Props {
	endpoint, style, admin := phpvalue.OrEmpty(storage.Endpoint), storage.UsePathStyleEndpoint, c.Team.Admin()
	key, login := any(""), "password"
	if admin {
		key = nil // For a key that cannot be decrypted.
		if text, err := storage.Key.Open(c.App.Crypt); err == nil {
			key = text
		}
	}
	if apiwrite.Bool(storage.PrivateKeyID) {
		login = "key"
	}
	return inertia.P("name", storage.Name, "description", storage.Description, "endpoint", storage.Endpoint, "endpointParts", splitURL(endpoint), "serverParts", splitServer(endpoint),
		"bucket", storage.Bucket, "region", storage.Region, "usePathStyleEndpoint", style, "usePathStyleEndpointChanged", style != acceptsPathStyle(endpoint),
		"skipTlsVerification", storage.SkipTLSVerification, "key", key, "secret", "", "hasSavedSecret", admin && phpvalue.Filled(storage.Secret.Text(c.App.Crypt)),
		"privateKeyId", storage.PrivateKeyID, "sftpAuth", login, "isUsable", storage.IsUsable)
}

// hostKey has the fingerprint of the saved SFTP host key, as ssh-keygen -l prints it.
func hostKey(storage *models.S3Storage) inertia.Props {
	saved := phpvalue.OrEmpty(storage.SftpHostKey)
	if !apiwrite.Bool(saved) {
		return inertia.P("fingerprint", nil, "saved", false)
	}
	_, encoded, _ := strings.Cut(saved, " ")
	encoded, _, _ = strings.Cut(encoded, " ")
	blob, _ := base64.StdEncoding.DecodeString(encoded)
	sum := sha256.Sum256(blob)
	return inertia.P("fingerprint", "SHA256:"+base64.RawStdEncoding.EncodeToString(sum[:]), "saved", true)
}

// toasts is the toasts field of a JSON answer: kind, title or null, and HTML text.
func toasts(kind string, title any, html string) [][]any { return [][]any{{kind, title, html}} }

const unauthorized = "This action is unauthorized."

// Update is UpdateS3Storage: it saves the values only when the connection works. Every failure is a toast, and the form
// goes back to the saved values.
func Update(c *webauth.Context) (*webauth.Response, error) {
	in := readSent(c)
	var storage *models.S3Storage
	failure := ""
	err := open(c, func(u *apiwrite.Unit, opened *models.S3Storage) (err error) {
		storage = opened
		if !c.Team.Admin() {
			failure = unauthorized
			return nil
		}
		values := in.values(storage)
		if errs := in.check(c, u, storage, values); errs.Any() {
			failure = errs.Summary()
			return nil
		}
		for _, field := range []string{"key", "secret"} {
			values.Set(field, phpvalue.Trim(values.Text(field)))
		}
		tested, err := draft(u, storage, values)
		if err != nil {
			return err
		}
		if failure, err = storageprobe.Check(u, webshell.Jobs(c), c.RouteURL("settings.advanced"), tested); err != nil || failure != "" {
			return err
		}
		if err := models.Refresh(u.Ctx, storage); err != nil {
			return err
		}
		// PHP saves the values before the test and the result after it, so the audit log has two entries.
		submitted := columns(storage.Type, values, storage.Secret.Text(u.Crypt))
		submitted.Set("is_usable", values.Get("isUsable"))
		if err := models.Update(u.Ctx, storage, submitted); err != nil {
			return err
		}
		return models.Update(u.Ctx, storage, apiwrite.M("sftp_host_key", tested.Raw("sftp_host_key"), "use_path_style_endpoint", tested.Raw("use_path_style_endpoint"),
			"is_usable", true, "unusable_email_sent", false))
	})
	if err != nil {
		return nil, err
	}
	if failure != "" {
		return c.JSON(200, inertia.P("ok", false, "form", formState(c, storage), "hostKey", hostKey(storage), "toasts", toasts("error", nil, phpvalue.EscapeHTML(failure))))
	}
	return c.JSON(200, inertia.P("ok", true, "name", storage.Name, "isUsable", true, "hasSavedSecret", phpvalue.Filled(storage.Secret.Text(c.App.Crypt)), "usePathStyleEndpoint", storage.UsePathStyleEndpoint,
		"hostKey", hostKey(storage), "toasts", toasts("success", nil, "Storage settings updated and connection verified.")))
}

// TestConnection is TestS3StorageConnection: it tests the values of the form, and saves only the result.
func TestConnection(c *webauth.Context) (*webauth.Response, error) {
	const failed = "Failed to test connection."
	in := readSent(c)
	var storage *models.S3Storage
	var tested *apiwrite.Record
	var asked bool
	failure := ""
	err := open(c, func(u *apiwrite.Unit, opened *models.S3Storage) (err error) {
		storage = opened
		if !c.Team.Admin() {
			return nil
		}
		values := in.values(storage)
		asked = apiwrite.Bool(values.Get("usePathStyleEndpoint"))
		if tested, err = draft(u, storage, values); err != nil {
			return err
		}
		if failure, err = storageprobe.Check(u, webshell.Jobs(c), c.RouteURL("settings.advanced"), tested); err != nil {
			return err
		}
		if err := models.Refresh(u.Ctx, storage); err != nil {
			return err
		}
		result := apiwrite.M("is_usable", tested.Get("is_usable"), "unusable_email_sent", tested.Get("unusable_email_sent"))
		if failure == "" && tested.Text("endpoint") == phpvalue.OrEmpty(storage.Endpoint) {
			result.Set("sftp_host_key", tested.Raw("sftp_host_key"))
		}
		return models.Update(u.Ctx, storage, result)
	})
	if err != nil {
		return nil, err
	}
	if tested == nil {
		return c.JSON(200, inertia.P("isUsable", storage.IsUsable, "usePathStyleEndpoint", nil, "toasts", toasts("error", failed, unauthorized)))
	}
	var style any
	message := toasts("error", failed, phpvalue.EscapeHTML(failure))
	if failure == "" {
		usesPathStyle := apiwrite.Bool(tested.Raw("use_path_style_endpoint"))
		style = usesPathStyle
		text := "Tested by listing the backup directory."
		switch {
		case asked && !usesPathStyle:
			text = `The provider rejects path-style URLs, so "Use path-style URLs" is now off. Save to keep it.`
		case tested.Text("type") == "s3":
			text = `Tested with "ListObjectsV2" action.`
		}
		message = toasts("success", "Connection is working.", phpvalue.EscapeHTML(text))
	}
	return c.JSON(200, inertia.P("isUsable", tested.Get("is_usable"), "usePathStyleEndpoint", style, "hostKey", hostKey(storage), "toasts", message))
}

func ResetHostKey(c *webauth.Context) (*webauth.Response, error) {
	err := openToChange(c, func(u *apiwrite.Unit, storage *models.S3Storage) error {
		return models.Update(u.Ctx, storage, apiwrite.M("sftp_host_key", nil, "is_usable", false))
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(200, inertia.P("isUsable", false, "hostKey", inertia.P("fingerprint", nil, "saved", false),
		"toasts", toasts("success", "Host key removed.", "Validate the connection to save the current host key of the server.")))
}

func Delete(c *webauth.Context) (*webauth.Response, error) {
	err := open(c, func(u *apiwrite.Unit, storage *models.S3Storage) error {
		if !c.Team.Admin() {
			return nil
		}
		return models.Delete(u.Ctx, storage)
	})
	if err != nil {
		return nil, err
	}
	if !c.Team.Admin() {
		return c.JSON(200, inertia.P("toast", webshell.HtmlToast("error", unauthorized)))
	}
	return c.JSON(200, inertia.P("redirect", c.Path("storage.index")))
}
