package webdata

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/apiwritestorages"
	"app/internal/compose/php"
	"app/internal/dockerconf"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/storages"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"

	"github.com/jackc/pgx/v5/pgconn"
)

// registerPersistentStorage adds the actions of PersistentStorageSection.
func registerPersistentStorage() {
	for name, handler := range map[string]webauth.Handler{
		"add-volume":            onMounts("update", addVolume),
		"add-file":              onMounts("update", addFileMount),
		"add-host-file":         onMounts("update", addHostFileMount),
		"add-directory":         onMounts("update", addDirectoryMount),
		"volume-update":         onMounts("update", updateVolumes),
		"volume-preview-suffix": onMounts("update", savePreviewSuffix),
		"volume-delete":         onMounts("delete", deleteVolumeMount),
		"existing-volumes":      onMounts("update", listServerVolumes),
		"file-save":             onFile("update", saveFileMount),
		"file-settings":         onFile("update", saveFileSettings),
		"file-convert":          onFile("update", convertFileMount),
		"file-load":             onFile("update", loadFileMount),
		"file-delete":           onFile("delete", deleteFileMount),
		"file-variable-path":    onFile("update", useVariablePath),
	} {
		webresource.AddAction(webresource.Every, "persistent-storage."+name, handler)
	}
	webresource.AddAction([]string{"application", "service"}, "persistent-storage.volume-usage", onMounts("update", showVolumeUsage))
}

// onMounts finds the storage block of the field "target" in the resource of the route and checks an ability on it.
func onMounts(ability string, fn func(*mounts) (*webauth.Response, error)) webauth.Handler {
	return webresource.Action("", func(p *webresource.Page) (*webauth.Response, error) {
		target := "self"
		if value, sent := p.Input["target"]; sent {
			target = apiwrite.String(value)
		}
		if p.Type != "service" {
			if target != "self" {
				return nil, webauth.NotFound
			}
			if err := p.Authorize(ability); err != nil {
				return nil, err
			}
			return fn(&mounts{p, p.Record, target})
		}
		kind, number, _ := strings.Cut(target, ":")
		id, err := strconv.ParseInt(number, 10, 64)
		if err != nil || strings.Trim(number, "0123456789") != "" || kind != "application" && kind != "database" {
			return nil, webauth.NotFound
		}
		part, err := webplace.First(p.Unit, "service_"+kind, "id", "id=$1 AND service_id=$2 AND deleted_at IS NULL", id, p.Record.ID())
		if err != nil {
			return nil, err
		}
		if part == nil {
			return nil, &webauth.Abort{Status: http.StatusNotFound, Message: fmt.Sprintf(`No query results for model [App\Models\Service%s] %d`, strings.ToUpper(kind[:1])+kind[1:], id)}
		}
		// The policy of a part drops the reason of the policy of the service.
		allowed, err := p.Can(ability)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, webauth.Forbidden
		}
		return fn(&mounts{p, part, target})
	})
}

type fileCall struct {
	*mounts
	*storages.File
}

func onFile(ability string, fn func(*fileCall) (*webauth.Response, error)) webauth.Handler {
	return onMounts(ability, func(m *mounts) (*webauth.Response, error) {
		if errs := m.Form().Validate(nil, apiwrite.F("id", "required|integer")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		volume, err := m.find(fileModel, m.Form().Get("id"))
		if err != nil {
			return nil, err
		}
		return fn(&fileCall{m, m.file(volume)})
	})
}

// find is the storage with the id in the block.
func (m *mounts) find(kind string, id any) (*apiwrite.Record, error) {
	volume, err := webplace.First(m.Unit, kind, "id", "id=$1 AND resource_type=$2 AND resource_id=$3", apiwrite.Int(id), m.owner.Model.Class, m.owner.ID())
	if err == nil && volume == nil {
		err = webauth.Missing(map[string]string{volumeModel: "LocalPersistentVolume", fileModel: "LocalFileVolume"}[kind])
	}
	return volume, err
}

// failed shows the message of an exception. A failure of the database or a request that ended stays an error.
func (m *mounts) failed(err error, show func(string) (*webauth.Response, error)) (*webauth.Response, error) {
	if _, isDatabase := errors.AsType[*pgconn.PgError](err); isDatabase || m.Err() != nil {
		return nil, err
	}
	return show(err.Error())
}

func (m *mounts) error(message string) (*webauth.Response, error) {
	return webresource.Error(m.Context, webresource.E(message))
}

// dialog is the answer of a confirmation: one toast in the field "toast".
func (m *mounts) dialog(kind, message string) (*webauth.Response, error) {
	return m.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", strings.ToLower(kind), "title", kind, "description", message)))
}

func (m *mounts) dialogError(message string) (*webauth.Response, error) {
	return m.dialog("Error", webresource.E(message))
}

func (m *mounts) empty() (*webauth.Response, error) { return m.JSON(http.StatusOK, []any{}) }

// added is the answer of an add form. tab is the tab with the new storage.
func (m *mounts) added(message, tab string) (*webauth.Response, error) {
	return webresource.Toasts(m.Context, inertia.P("tab", tab), toast("success", message))
}

// refused shows the first message of a form as a toast, or gives nil.
func (m *mounts) refused(messages apiwrite.Messages, fields ...apiwrite.FieldRules) (*webauth.Response, error) {
	errs := m.Form().Validate(messages, fields...)
	if !errs.Any() {
		return nil, nil
	}
	return m.error(webauth.Errors(errs).Summary())
}

var (
	volumeName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	coolifyVolume = regexp.MustCompile(`(?i)^coolify([-_.]|$)`)
	lineBreak     = regexp.MustCompile(`\r\n|\r|\n`)
)

// serverVolumes is ResourceStorageMounts::existingVolumesOnServer(). message is the text of a failure for the user.
func (m *mounts) serverVolumes() (names []string, message string, err error) {
	server, err := m.server()
	if err != nil {
		return nil, "", err
	}
	if server == nil {
		return nil, "", fmt.Errorf("the %s %s has no server", m.Type, m.Record.UUID())
	}
	saved, err := m.list(volumeModel)
	if err != nil {
		return nil, "", err
	}
	if err := m.Unit.Commit(); err != nil {
		return nil, "", err
	}
	out, err := m.Unit.Remote.Run(m, server, []string{"docker volume ls --format '{{.Name}}'"}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return nil, err.Error(), m.Err()
	}
	if out.Null {
		return nil, "Could not load Docker volumes from the server.", nil
	}
	names = []string{}
	for _, name := range lineBreak.Split(out.Text, -1) {
		name = phpvalue.Trim(name)
		if volumeName.MatchString(name) && !coolifyVolume.MatchString(name) && !slices.Contains(names, name) &&
			!slices.ContainsFunc(saved, func(volume *apiwrite.Record) bool { return volume.Text("name") == name }) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, "", nil
}

func listServerVolumes(m *mounts) (*webauth.Response, error) {
	names, message, err := m.serverVolumes()
	if err != nil {
		return nil, err
	}
	if message != "" {
		return webresource.Toasts(m.Context, inertia.P("volumes", []string{}), toast("error", webresource.E(message)))
	}
	return m.JSON(http.StatusOK, inertia.P("volumes", names))
}

func addVolume(m *mounts) (*webauth.Response, error) {
	form := m.Form()
	field, existing, names := "name", form.Filled("existing_volume"), []string(nil)
	nameRules, existingRules := apiwrite.RulesOf("volumeNameRules()"), apiwrite.RulesOf("volumeNameRules(required: false)")
	if existing {
		var message string
		var err error
		if names, message, err = m.serverVolumes(); err != nil {
			return nil, err
		}
		if message != "" {
			return m.error(message)
		}
		field, nameRules = "existing_volume", existingRules
	}
	messages := apiwrite.Messages{
		"existing_volume.in":    "The selected volume is not available on this server.",
		"existing_volume.regex": "The selected volume has an invalid Docker volume name.",
	}
	for _, source := range []string{"volumeNameMessages()", "volumeMountPathMessages()"} {
		for key, text := range apiwrite.MessagesOf(source) {
			messages[key] = text
		}
	}
	if refused, err := m.refused(messages, apiwrite.F("name", nameRules...), apiwrite.F("existing_volume", append(slices.Clone(existingRules), "in:"+strings.Join(names, ","))...),
		apiwrite.F("mount_path", append([]any{"required"}, apiwrite.RulesOf("volumeMountPathRules()")...)...)); refused != nil || err != nil {
		return refused, err
	}
	if m.Type == "application" {
		reason, err := m.unavailable()
		if err != nil {
			return nil, err
		}
		if reason != "" {
			return webresource.Toasts(m.Context, nil, webresource.Toast{Type: "error", Title: "Failed to add volume.", Text: webresource.E(reason)})
		}
	}
	name := form.Text("existing_volume")
	if !existing {
		name = m.owner.UUID() + "-" + form.Text("name")
	}
	volume := m.Unit.New(volumeModel)
	if err := volume.Fill(apiwrite.M("name", name, "mount_path", form.Text("mount_path"), "host_path", nil, "resource_id", m.owner.ID(), "resource_type", m.owner.Model.Class,
		"is_external", existing, "is_preview_suffix_enabled", !existing)); err != nil {
		return nil, err
	}
	taken, err := m.Unit.Exists("local_persistent_volumes WHERE name=$1 AND resource_id=$2 AND resource_type=$3", volume.Raw("name"), m.owner.ID(), m.owner.Model.Class)
	if err != nil {
		return nil, err
	}
	if taken {
		return fieldError(m.Context, field, "The name is in use by another volume of this resource.")
	}
	if err := m.Unit.Save(volume); err != nil {
		return nil, err
	}
	if err := m.audit("created", volume); err != nil {
		return nil, err
	}
	return m.added("Volume added successfully", "volumes")
}

// addMount creates a file, a directory or a host file mount. message and tab are for the answer.
func (m *mounts) addMount(message, tab, host, mount string, more ...any) (*webauth.Response, error) {
	taken, err := m.Unit.Exists("local_file_volumes WHERE fs_path=$1 AND mount_path=$2 AND resource_id=$3 AND resource_type=$4", host, mount, m.owner.ID(), m.owner.Model.Class)
	if err != nil {
		return nil, err
	}
	if taken {
		// PHP shows the SQL text of the unique index here.
		return m.error("This resource already mounts " + host + " at " + mount + ".")
	}
	volume, err := m.Unit.Create(fileModel, apiwrite.M(append(append([]any{"fs_path", host, "mount_path", mount}, more...), "resource_id", m.owner.ID(), "resource_type", m.owner.Model.Class)...))
	if err != nil {
		return nil, err
	}
	if err := m.audit("created", volume); err != nil {
		return nil, err
	}
	return m.added(message, tab)
}

// checkHostPath is LocalFileVolume::assertHostPathOnServer().
func (m *mounts) checkHostPath(host string, isDirectory bool) error {
	volume := m.Unit.New(fileModel)
	if err := volume.Fill(apiwrite.M("fs_path", host, "resource_id", m.owner.ID(), "resource_type", m.owner.Model.Class)); err != nil {
		return err
	}
	file, directory := m.file(volume), storages.Workdir(m.Record)
	inside := host == directory || strings.HasPrefix(host, directory+"/")
	if !inside && isDirectory {
		return nil
	}
	server, err := file.Server()
	if err != nil {
		return err
	}
	if err := m.Unit.Commit(); err != nil {
		return err
	}
	if inside {
		return file.On(server).AssertConfined(m, directory, host)
	}
	return file.On(server).AssertNoSymlink(m, host)
}

func addFileMount(m *mounts) (*webauth.Response, error) {
	if refused, err := m.refused(nil, apiwrite.F("file_storage_path", "required|string"), apiwrite.F("file_storage_source", "nullable|string"), apiwrite.F("file_storage_content", "nullable|string")); refused != nil || err != nil {
		return refused, err
	}
	form, directory := m.Form(), storages.Workdir(m.Record)
	mount, err := apiwritestorages.MountPath(form.Text("file_storage_path"), "file storage path")
	if err != nil {
		return m.error(err.Error())
	}
	// The mount path has no ".." here, so it stays inside the directory.
	host := strings.TrimSuffix(directory+mount, "/")
	if form.Filled("file_storage_source") {
		if host, err = apiwritestorages.HostPath(directory, form.Text("file_storage_source"), "file storage source path"); err == nil {
			err = m.checkHostPath(host, false)
		}
		if err != nil {
			return m.failed(err, m.error)
		}
	}
	return m.addMount("File mount added successfully", "files", host, mount, "content", form.Get("file_storage_content"), "is_directory", false)
}

func addHostFileMount(m *mounts) (*webauth.Response, error) {
	if refused, err := m.refused(nil, apiwrite.F("host_file_storage_source", "required|string"), apiwrite.F("host_file_storage_destination", "required|string")); refused != nil || err != nil {
		return refused, err
	}
	host, err := dockerconf.HostFilePath(m.Form().Text("host_file_storage_source"), "host file source path")
	var mount string
	if err == nil {
		mount, err = apiwritestorages.MountPath(m.Form().Text("host_file_storage_destination"), "host file destination path")
	}
	if err != nil {
		return m.error(err.Error())
	}
	return m.addMount("Host file mount added successfully", "files", host, mount, "content", nil, "is_directory", false, "is_host_file", true)
}

func addDirectoryMount(m *mounts) (*webauth.Response, error) {
	if refused, err := m.refused(nil, apiwrite.F("file_storage_directory_source", "required|string"), apiwrite.F("file_storage_directory_destination", "required|string")); refused != nil || err != nil {
		return refused, err
	}
	host, err := apiwritestorages.HostPath(storages.Workdir(m.Record), m.Form().Text("file_storage_directory_source"), "storage source path")
	var mount string
	if err == nil {
		mount, err = apiwritestorages.MountPath(m.Form().Text("file_storage_directory_destination"), "storage destination path")
	}
	if err == nil {
		err = m.checkHostPath(host, true)
	}
	if err != nil {
		return m.failed(err, m.error)
	}
	return m.addMount("Directory mount added successfully", "directories", host, mount, "is_directory", true)
}

// saveVolume is UpdatePersistentVolume::saveAndAudit().
func (m *mounts) saveVolume(volume *apiwrite.Record, pairs ...any) error {
	if err := volume.Fill(apiwrite.M(pairs...)); err != nil {
		return err
	}
	changed := volume.ChangedFields()
	if err := m.Unit.Save(volume); err != nil {
		return err
	}
	if len(changed) == 0 {
		return nil
	}
	return m.audit("updated", volume, "changed_fields", changed)
}

func updateVolumes(m *mounts) (*webauth.Response, error) {
	form, messages := m.Form(), apiwrite.Messages{}
	for key, text := range apiwrite.MessagesOf("volumeMountPathMessages()") {
		messages["forms.*.mountPath."+strings.TrimPrefix(key, "mount_path.")] = text
	}
	messages["attributes.forms.*.name"], messages["attributes.forms.*.mountPath"] = "name", "mount"
	if errs := form.Validate(messages, apiwrite.F("forms", "required|array|min:1"), apiwrite.F("forms.*.id", "required|integer"), apiwrite.F("forms.*.name", apiwrite.RulesOf("volumeNameRules()")...),
		apiwrite.F("forms.*.mountPath", append([]any{"required"}, apiwrite.RulesOf("volumeMountPathRules()")...)...), apiwrite.F("forms.*.isPreviewSuffixEnabled", "required|boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	confirmed, _ := form.Get("confirmedRename").(*apiwrite.Map)
	for _, item := range items(form.Get("forms")) {
		fields := item.(*apiwrite.Map)
		volume, err := m.find(volumeModel, fields.Get("id"))
		if err != nil {
			return nil, webauth.Keep(err)
		}
		if m.isManaged() {
			return webresource.Error(m.Context, "This volume is read-only.")
		}
		shared, err := apiwritestorages.IsShared(m.Unit, m.owner, volume, m.TeamID)
		if err != nil {
			return nil, err
		}
		name, saved := apiwrite.String(fields.Get("name")), volume.Text("name")
		changes := []any{"mount_path", apiwrite.String(fields.Get("mountPath"))}
		if !apiwrite.Bool(volume.Raw("is_external")) && !shared && name != saved {
			if confirmed == nil || apiwrite.Int(confirmed.Get("storageId")) != volume.ID() || confirmed.Get("from") != any(saved) || confirmed.Get("to") != any(name) {
				return m.JSON(http.StatusOK, inertia.P("pendingRename", inertia.P("storageId", volume.ID(), "from", saved, "to", name)))
			}
			changes = append([]any{"name", name}, changes...)
		}
		if err := m.saveVolume(volume, changes...); err != nil {
			return nil, webauth.Keep(err)
		}
	}
	return webresource.Success(m.Context, "Storage updated successfully")
}

func savePreviewSuffix(m *mounts) (*webauth.Response, error) {
	form := m.Form()
	if errs := form.Validate(nil, apiwrite.F("id", "required|integer"), apiwrite.F("isPreviewSuffixEnabled", "required|boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	volume, err := m.find(volumeModel, form.Get("id"))
	if err != nil {
		return nil, err
	}
	if err := m.saveVolume(volume, "is_preview_suffix_enabled", form.Boolean("isPreviewSuffixEnabled", false)); err != nil {
		return nil, err
	}
	return webresource.Success(m.Context, "Storage updated successfully")
}

// confirmed checks the choices and the password of a confirmation.
func (m *mounts) confirmed(fields ...apiwrite.FieldRules) error {
	if errs := m.Form().Validate(nil, append(fields, apiwrite.F("selectedActions", "array"), apiwrite.F("selectedActions.*", "string"))...); errs.Any() {
		return webauth.Errors(errs)
	}
	return m.EnsurePassword(m.Form().Text("password"))
}

func (m *mounts) chose(action string) bool {
	return slices.Contains(items(m.Form().Get("selectedActions")), any(action))
}

func deleteVolumeMount(m *mounts) (*webauth.Response, error) {
	if err := m.confirmed(apiwrite.F("id", "required|integer")); err != nil {
		return nil, err
	}
	volume, err := m.find(volumeModel, m.Form().Get("id"))
	if err != nil {
		return nil, err
	}
	shared, err := apiwritestorages.IsShared(m.Unit, m.owner, volume, m.TeamID)
	if err != nil {
		return nil, err
	}
	if shared {
		return m.dialogError("This volume is connected to a SQLite database. Unlink it on the SQLite database page.")
	}
	if m.isManaged() {
		state := &composeState{}
		if err := state.load(m.Page); err != nil {
			return nil, err
		}
		if entry := state.entry(m, volume); entry.Declared && !entry.IgnoresDriverOptions {
			return m.dialogError("This volume is managed by the current Docker Compose file.")
		}
	}
	backups, err := m.Unit.Exists(volumeBackups, volume.ID())
	if err != nil {
		return nil, err
	}
	if backups {
		return m.dialogError("Delete this volume backup schedule and its archives before deleting the volume.")
	}
	fromDocker := m.chose("deleteDockerVolume") && !apiwrite.Bool(volume.Raw("is_external"))
	if fromDocker {
		if m.Type == "database" {
			// PHP reads the server of a service here, which a database does not have.
			return nil, errors.New("PHP cannot delete the Docker volume of a database here")
		}
		server, err := m.server()
		if err != nil {
			return nil, err
		}
		if err := m.Unit.Commit(); err != nil {
			return nil, err
		}
		if _, err := m.Unit.Remote.Run(m, server, []string{"docker volume rm -f " + remote.Quote(volume.Text("name"))}, remote.Opts{}); err != nil {
			return m.failed(err, func(message string) (*webauth.Response, error) {
				return m.dialogError("Failed to delete the Docker volume: " + message)
			})
		}
	}
	if err := m.Unit.Delete(volume); err != nil {
		return nil, err
	}
	if err := m.audit("deleted", volume, "docker_volume_deleted", fromDocker); err != nil {
		return nil, err
	}
	return m.empty()
}

// showVolumeUsage gives the containers that still mount a volume that the Compose file does not have.
func showVolumeUsage(m *mounts) (*webauth.Response, error) {
	volumes, err := m.list(volumeModel)
	if err != nil {
		return nil, err
	}
	state, stale := &composeState{}, []*apiwrite.Record{}
	if m.isManaged() {
		if err := state.load(m.Page); err != nil {
			return nil, err
		}
		for _, volume := range volumes {
			if m.isStale(state.entry(m, volume)) {
				stale = append(stale, volume)
			}
		}
	}
	if len(stale) == 0 {
		return m.JSON(http.StatusOK, inertia.P("usage", []any{}))
	}
	server, err := m.server()
	if err != nil {
		return nil, err
	}
	if err := m.Unit.Commit(); err != nil {
		return nil, err
	}
	// Without an answer of the server, no container is known.
	out, err := m.Unit.Remote.Run(m, server, []string{"timeout -k 5s 30s docker ps -a --no-trunc --format '{{.Names}} {{.Mounts}}'"}, remote.Opts{IgnoreErrors: true, Timeout: 45 * time.Second, MaxAttempts: 1})
	if err != nil && m.Err() != nil {
		return nil, err
	}
	usage := inertia.Props{}
	for _, volume := range stale {
		containers := []string{}
		for _, line := range lineBreak.Split(phpvalue.Trim(out.Text), -1) {
			name, mounted, _ := strings.Cut(line, " ")
			if php.Truthy(line) && slices.Contains(strings.Split(mounted, ","), volume.Text("name")) && !slices.Contains(containers, name) {
				containers = append(containers, name)
			}
		}
		usage = usage.With(strconv.FormatInt(volume.ID(), 10), containers)
	}
	return m.JSON(http.StatusOK, inertia.P("usage", usage))
}

const (
	detachedEdit     = "This storage is not in the Docker Compose file anymore and cannot be edited."
	detachedChange   = "This storage is not in the Docker Compose file anymore. Coolify does not change its files on the server."
	changedElsewhere = "This file mount changed somewhere else. Coolify loaded the saved version. Make your change again."
	hostFileEdit     = "Host file mounts are bind-only and cannot be edited from the UI."
	tooLargeEdit     = "File on server is too large to edit from the UI."
)

func (f *fileCall) isHostFile() bool { return apiwrite.Bool(f.File.Raw("is_host_file")) }

// checkForm checks the fields of the editor. isOld tells that the file changed after the form loaded it.
func (f *fileCall) checkForm() (isOld bool, err error) {
	if errs := f.Form().Validate(nil, apiwrite.F("loadedVersion", "required|string|max:64"), apiwrite.F("content", "nullable|string"),
		apiwrite.F("isBasedOnGit", "required|boolean"), apiwrite.F("isPreviewSuffixEnabled", "required|boolean")); errs.Any() {
		return false, webauth.Errors(errs)
	}
	return f.Form().Text("loadedVersion") != savedVersion(f.File.Record), nil
}

// change saves fields of the file and records what changed.
func (f *fileCall) change(operation string, pairs ...any) error {
	if err := f.Fill(apiwrite.M(pairs...)); err != nil {
		return err
	}
	changed := f.ChangedFields()
	if err := f.mounts.Unit.Save(f.File.Record); err != nil {
		return err
	}
	return f.auditUpdate(changed, operation)
}

func (f *fileCall) auditUpdate(changed []string, operation string) error {
	if len(changed) == 0 {
		return nil
	}
	extra := []any{"changed_fields", changed}
	if operation != "" {
		extra = append(extra, "operation", operation)
	}
	return f.audit("updated", f.File.Record, extra...)
}

// fields are the values of the editor.
func (f *fileCall) fields(content any) []any {
	form := f.Form()
	return []any{"content", content, "is_based_on_git", form.Boolean("isBasedOnGit", false), "is_preview_suffix_enabled", form.Boolean("isPreviewSuffixEnabled", false)}
}

func saveFileMount(f *fileCall) (*webauth.Response, error) {
	isOld, err := f.checkForm()
	if err != nil {
		return nil, err
	}
	volume := f.File.Record
	switch {
	case isDetached(volume):
		return webresource.Error(f.Context, detachedEdit)
	case f.isHostFile():
		return webresource.Error(f.Context, hostFileEdit)
	case isTooLarge(volume):
		return webresource.Error(f.Context, tooLargeEdit)
	case isOld:
		return webresource.Error(f.Context, changedElsewhere)
	}
	content := f.Form().Get("content")
	if apiwrite.Bool(volume.Raw("is_directory")) {
		content = nil
	}
	var before []any
	for _, field := range []string{"content", "is_directory", "is_based_on_git", "is_preview_suffix_enabled"} {
		before = append(before, field, volume.Get(field))
	}
	if err := volume.Fill(apiwrite.M(f.fields(content)...)); err != nil {
		return nil, err
	}
	changed := volume.ChangedFields()
	if err := f.mounts.Unit.Save(volume); err != nil {
		return nil, err
	}
	if err := f.File.Save(); err != nil {
		if volume.Fill(apiwrite.M(before...)) != nil || f.mounts.Unit.Save(volume) != nil {
			return nil, err
		}
		return f.failed(err, f.error)
	}
	if err := f.auditUpdate(changed, ""); err != nil {
		return nil, err
	}
	return webresource.Success(f.Context, "File updated.")
}

func saveFileSettings(f *fileCall) (*webauth.Response, error) {
	isOld, err := f.checkForm()
	if err != nil {
		return nil, err
	}
	switch {
	case f.isHostFile():
		return webresource.Error(f.Context, hostFileEdit)
	case isTooLarge(f.File.Record):
		return webresource.Error(f.Context, tooLargeEdit)
	case isOld:
		return webresource.Error(f.Context, changedElsewhere)
	}
	if err := f.change("", f.fields(f.Form().Get("content"))...); err != nil {
		return nil, err
	}
	return webresource.Success(f.Context, "File updated.")
}

func convertFileMount(f *fileCall) (*webauth.Response, error) {
	if errs := f.Form().Validate(nil, apiwrite.F("toDirectory", "required|boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	toDirectory := f.Form().Boolean("toDirectory", false)
	if isDetached(f.File.Record) {
		return f.dialogError(detachedChange)
	}
	readOnly, err := f.IsReadOnly()
	if err != nil {
		return nil, err
	}
	if readOnly {
		return f.dialogError("Read-only storage cannot be converted. Its files stay on the server.")
	}
	backups, err := f.mounts.Unit.Exists(directoryBackups, f.File.ID())
	if err != nil {
		return nil, err
	}
	if !toDirectory && backups {
		return f.dialogError("Delete this directory backup schedule and its archives before converting it to a file.")
	}
	if f.isHostFile() {
		return f.dialogError("Host file mounts are bind-only and cannot be converted.")
	}
	if err := f.File.Delete(); err != nil {
		return f.failed(err, f.dialogError)
	}
	changes, operation := []any{"is_directory", toDirectory, "content", nil}, "converted_to_file"
	if toDirectory {
		changes, operation = append(changes, "is_based_on_git", false), "converted_to_directory"
	} else if f.Type == "application" {
		settings, err := f.Settings()
		if err != nil {
			return nil, err
		}
		if settings != nil && apiwrite.Bool(settings.Raw("is_preserve_repository_enabled")) {
			changes = append(changes, "is_based_on_git", true)
		}
	}
	if err := f.Fill(apiwrite.M(changes...)); err != nil {
		return nil, err
	}
	changed := f.ChangedFields()
	if err := f.File.Save(); err != nil {
		return f.failed(err, f.dialogError)
	}
	if err := f.mounts.Unit.Save(f.File.Record); err != nil {
		return nil, err
	}
	if err := f.auditUpdate(changed, operation); err != nil {
		return nil, err
	}
	return f.empty()
}

func loadFileMount(f *fileCall) (*webauth.Response, error) {
	if f.isHostFile() {
		return f.error("Host file mounts are bind-only and cannot be loaded from the server.")
	}
	server, err := f.Server()
	if err != nil {
		return nil, err
	}
	if err := f.mounts.Unit.Commit(); err != nil {
		return nil, err
	}
	content, err := f.On(server).Load(f.mounts.Unit.Ctx, f.File.Record)
	if err != nil {
		return f.failed(err, f.error)
	}
	if content != nil {
		if err := f.Fill(apiwrite.M("content", *content, "is_directory", false)); err != nil {
			return nil, err
		}
		if err := f.mounts.Unit.Save(f.File.Record); err != nil {
			return nil, err
		}
	}
	return webresource.Success(f.Context, "File storage loaded from server.")
}

func deleteFileMount(f *fileCall) (*webauth.Response, error) {
	if err := f.confirmed(); err != nil {
		return nil, err
	}
	volume := f.File.Record
	backups, err := f.mounts.Unit.Exists(directoryBackups, volume.ID())
	if err != nil {
		return nil, err
	}
	if backups {
		return f.dialogError("Delete this directory backup schedule and its archives before deleting the directory.")
	}
	message, name := "File deleted.", "File"
	if apiwrite.Bool(volume.Raw("is_directory")) {
		message, name = "Directory deleted.", "Directory"
	} else if f.isHostFile() {
		message = "Host file mount removed."
	}
	if isDetached(volume) {
		message = "Storage record deleted. The files on the server stay."
	}
	fromServer := canDeleteFromServer(f.File) && f.chose("permanently_delete")
	if fromServer {
		message = name + " deleted from the server."
		if err := f.File.Delete(); err != nil {
			return f.failed(err, f.dialogError)
		}
	}
	if err := f.mounts.Unit.Delete(volume); err != nil {
		return nil, err
	}
	if err := f.audit("deleted", volume, "deleted_from_server", fromServer); err != nil {
		return nil, err
	}
	return f.dialog("Success", message)
}

func useVariablePath(f *fileCall) (*webauth.Response, error) {
	if isDetached(f.File.Record) {
		return f.dialogError(detachedChange)
	}
	source := f.File.Raw("variable_fs_path")
	if apiwrite.Blank(source) {
		return f.dialogError("This storage already uses its Compose source.")
	}
	if err := f.change("switched_to_variable_path", "fs_path", source, "variable_fs_path", nil, "pending_initialization", true); err != nil {
		return nil, err
	}
	return f.dialog("Success", "The storage uses the new path from the next deployment.")
}
