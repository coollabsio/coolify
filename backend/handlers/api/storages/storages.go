// Package storages ports the storage actions of ApplicationsController, DatabasesController and
// ServicesController, and VolumeBackupsController.
package storages

import (
	"errors"
	"fmt"
	"slices"

	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/envvars"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/internal/storages"
	"app/models"
)

const (
	volumeKind = "local_persistent_volume"
	fileKind   = "local_file_volume"

	missingDeploy = "Missing required permissions: deploy. "
	writesContent = "Coolify writes the file content on the server immediately, so it needs a token with the deploy permission."
	writesOutside = "A mount outside the resource directory needs a token with the deploy permission."
)

var (
	errNoStorage = apiwrite.FailMessage(404, "Storage not found.")
	errNoServer  = errors.New("the resource has no server")
)

// target is the resource of the route.
type target struct {
	*apiwrite.Resource
	call *apiwrite.Call
	kind string
}

// storage is a volume or a file storage with the resource or the part of the service that owns it.
type storage struct {
	*apiwrite.Record
	owner *apiwrite.Record
}

func (s *storage) isFile() bool { return s.Model.Type == fileKind }

// find loads the resource and checks the ability.
func find(c *apiwrite.Call, kind, ability string) (*target, error) {
	resource, err := c.FindRouted(kind)
	if err != nil {
		return nil, err
	}
	return &target{resource, c, kind}, c.Authorize(ability, resource)
}

func (t *target) deployOnly(reason string) error {
	if t.call.P.HasAbility("deploy") {
		return nil
	}
	return apiwrite.FailMessage(403, missingDeploy+reason)
}

// parts are the records that can own a storage: the resource itself, or the applications and databases of a service.
func (t *target) parts() ([]*apiwrite.Record, error) {
	if t.kind != "service" {
		return []*apiwrite.Record{t.Record}, nil
	}
	applications, err := t.call.List("service_application", "id", "service_id=$1", t.ID())
	if err != nil {
		return nil, err
	}
	databases, err := t.call.List("service_database", "id", "service_id=$1", t.ID())
	return append(applications, databases...), err
}

// storage finds a storage of the resource by one column, or gives the 404.
func (t *target) storage(column sqltext.SQL, value any, kinds ...string) (*storage, error) {
	parts, err := t.parts()
	if err != nil {
		return nil, err
	}
	for _, kind := range kinds {
		for _, part := range parts {
			rows, err := t.call.List(kind, "id", "resource_type=$1 AND resource_id=$2 AND "+column+"=$3", part.Model.Class, part.ID(), value)
			if err != nil {
				return nil, err
			}
			if len(rows) > 0 {
				return &storage{rows[0], part}, nil
			}
		}
	}
	return nil, errNoStorage
}

func (t *target) file(rec, owner *apiwrite.Record) (*storages.File, error) {
	volume, err := models.Of[models.LocalFileVolume](rec)
	return storages.New(t.call.Unit, volume, owner, t.Record), err
}

// isReadOnly is shouldBeReadOnlyInUI().
func (t *target) isReadOnly(s *storage) (bool, error) {
	if s.isFile() {
		file, err := t.file(s.Record, s.owner)
		if err != nil {
			return false, err
		}
		return file.IsReadOnly()
	}
	return t.composeVolumes(), nil
}

func (t *target) composeVolumes() bool {
	return t.kind == "service" || t.kind == "application" && t.Text("build_pack") == "dockercompose"
}

func (t *target) audit(action string, more ...any) error {
	return t.call.Audit("api."+t.kind+".storage_"+action, apiwrite.M(append([]any{"team_id", t.call.P.TeamID, t.kind + "_uuid", t.UUID()}, more...)...))
}

// show is the storage as JSON. The content of a file is a secret of the resource. The policies of the parts of a
// service have no rule for secrets, so only a token that reads all secrets of the team gets it there.
func (t *target) show(rec *apiwrite.Record) *apiwrite.Map {
	p := t.call.P
	visible := p.Sensitive || t.kind != "service" && p.HasAbility("read:sensitive") && p.Allows("read:sensitive", t.Project, t.Environment, t.UUID())
	out := apiwrite.M()
	for _, field := range rec.Fields() {
		if field != "content" || visible {
			out.Set(field, rec.Get(field))
		}
	}
	if rec.Model.Type == fileKind {
		content := rec.Get("content")
		out.Set("is_binary", content == any("[binary file]"))
		out.Set("is_too_large", content == any("[file too large to display]"))
		out.Set("is_detached_from_compose", isDetached(rec))
	}
	return out
}

func isDetached(rec *apiwrite.Record) bool { return rec.Raw("compose_status") == any("detached") }

func (t *target) hasDuplicateName(rec *apiwrite.Record) error {
	found, err := models.Exists[models.LocalPersistentVolume](t.call.Ctx, "name=$1 AND resource_id=$2 AND resource_type=$3 AND id<>$4", rec.Raw("name"), rec.Raw("resource_id"), rec.Raw("resource_type"), rec.ID())
	if err == nil && found {
		err = apiwrite.InvalidField("name", "The name is in use by another storage of this resource.")
	}
	return err
}

// wrongFields refuses fields that the storage type does not have. PHP gives texts here and not lists.
func wrongFields(in apiwrite.Input, fields ...string) error {
	errs := apiwrite.M()
	for _, field := range fields {
		if in.Has(field) {
			errs.Set(field, fmt.Sprintf("Field '%s' is not valid for type '%s'.", field, in.Text("type")))
		}
	}
	if errs.Len() == 0 {
		return nil
	}
	return apiwrite.Fail(422, apiwrite.M("message", "Validation failed.", "errors", errs))
}

func validate(in apiwrite.Input, creates, service bool) error {
	messages := apiwrite.APIMessages(apiwrite.MessagesOf("volumeMountPathMessages()"))
	path := []any{"string"}
	if in.Get("type") == any("persistent") {
		path = apiwrite.RulesOf("volumeMountPathRules()")
	}
	name := apiwrite.F("name", "string", "regex:/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/D")
	kind := apiwrite.F("type", "required|string|in:persistent,file")
	var errs *apiwrite.Errors
	if creates {
		rules := []apiwrite.FieldRules{kind}
		allowed := []string{"type", "name", "mount_path", "content", "is_directory", "is_host_file", "fs_path"}
		if service {
			rules, allowed = append(rules, apiwrite.F("resource_uuid", "required|string")), append(allowed, "resource_uuid")
		}
		errs = in.Validate(messages, append(rules, name, apiwrite.F("mount_path", append([]any{"required"}, path...)...),
			apiwrite.F("content", "string|nullable"), apiwrite.F("is_directory", "boolean"), apiwrite.F("is_host_file", "boolean"), apiwrite.F("fs_path", "string"))...).Extra(in, allowed...)
	} else {
		errs = in.Validate(messages, apiwrite.F("uuid", "string"), apiwrite.F("id", "integer"), kind, apiwrite.F("is_preview_suffix_enabled", "boolean"),
			name, apiwrite.F("mount_path", path...), apiwrite.F("content", "string|nullable")).
			Extra(in, "uuid", "id", "type", "is_preview_suffix_enabled", "name", "mount_path", "content")
	}
	if errs.Any() {
		return apiwrite.Invalid(errs)
	}
	return nil
}

// Create is create_storage().
func Create(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		t, err := find(c, kind, "update")
		if err != nil {
			return nil, err
		}
		if err := validate(in, true, kind == "service"); err != nil {
			return nil, err
		}
		owner := t.Record
		if kind == "service" {
			if owner, err = t.part(in.Text("resource_uuid")); err != nil {
				return nil, err
			}
		}
		if in.Text("type") == "persistent" {
			volume, err := t.createVolume(in, owner)
			if err != nil {
				return nil, err
			}
			return apiwrite.JSON(201, t.show(volume))
		}
		if err := wrongFields(in, "name"); err != nil {
			return nil, err
		}
		attributes, err := t.newFile(in, owner)
		if err != nil {
			return nil, err
		}
		file, err := c.Create(fileKind, attributes)
		if err != nil {
			return nil, err
		}
		if err := t.audit("created", "storage_uuid", file.UUID(), "storage_id", file.ID(), "storage_type", in.Get("type"), "mount_path", file.Get("mount_path")); err != nil {
			return nil, err
		}
		return apiwrite.JSON(201, t.show(file))
	}
}

func (t *target) part(uuid string) (*apiwrite.Record, error) {
	for _, kind := range []string{"service_application", "service_database"} {
		rows, err := t.call.List(kind, "id", "service_id=$1 AND uuid=$2", t.ID(), uuid)
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			return rows[0], nil
		}
	}
	return nil, apiwrite.NotFound("Service resource")
}

func (t *target) createVolume(in apiwrite.Input, owner *apiwrite.Record) (*apiwrite.Record, error) {
	const composeMessage = "Add the volume to the Docker Compose file. A volume that is not in the file is not mounted in the container."
	if t.kind == "service" {
		return nil, apiwrite.FailMessage(422, composeMessage)
	}
	if !apiwrite.Bool(in.Get("name")) {
		return nil, apiwrite.InvalidField("name", "The name field is required for persistent storages.")
	}
	if err := wrongFields(in, "content", "is_directory", "is_host_file", "fs_path"); err != nil {
		return nil, err
	}
	if t.composeVolumes() {
		return nil, apiwrite.FailMessage(422, composeMessage)
	}
	if t.kind == "application" {
		found, err := t.call.Exists("additional_destinations a JOIN servers s ON s.id=a.server_id WHERE a.application_id=$1 AND s.deleted_at IS NULL", t.ID())
		if err != nil {
			return nil, err
		}
		if found {
			return nil, apiwrite.FailMessage(422, "Applications that use multiple servers cannot have persistent storage because volumes are not shared between servers.")
		}
	}
	volume := t.call.New(volumeKind)
	if err := volume.Fill(apiwrite.M("name", owner.UUID()+"-"+in.Text("name"), "mount_path", in.Get("mount_path"), "resource_id", owner.ID(), "resource_type", owner.Model.Class)); err != nil {
		return nil, err
	}
	if err := t.hasDuplicateName(volume); err != nil {
		return nil, err
	}
	return volume, t.call.Save(volume)
}

// newFile gives the attributes of a new file storage.
func (t *target) newFile(in apiwrite.Input, owner *apiwrite.Record) (*apiwrite.Map, error) {
	isDirectory, isHostFile := in.Boolean("is_directory", false), in.Boolean("is_host_file", false)
	attributes := func(host, mount string, more ...any) *apiwrite.Map {
		return apiwrite.M(append(append([]any{"fs_path", host, "mount_path", mount}, more...), "resource_id", owner.ID(), "resource_type", owner.Model.Class)...)
	}
	directory := storages.Workdir(t.Record)
	switch {
	case isDirectory && isHostFile:
		return nil, apiwrite.InvalidField("is_host_file", "Host file mounts cannot also be directory mounts.")
	case isDirectory:
		if !apiwrite.Bool(in.Get("fs_path")) {
			return nil, apiwrite.InvalidField("fs_path", "The fs_path field is required for directory mounts.")
		}
		host, err := storages.HostPath(directory, in.Text("fs_path"), "storage source path")
		var mount string
		if err == nil {
			mount, err = storages.MountPath(in.Text("mount_path"), "storage destination path")
		}
		if err != nil {
			return nil, apiwrite.InvalidField("fs_path", err.Error())
		}
		if err := t.checkHostPath(attributes(host, "", "is_directory", true), owner); err != nil {
			return nil, err
		}
		return attributes(host, mount, "is_directory", true), nil
	case isHostFile:
		if !apiwrite.Bool(in.Get("fs_path")) {
			return nil, apiwrite.InvalidField("fs_path", "The fs_path field is required for host file mounts.")
		}
		if in.Filled("content") {
			return nil, apiwrite.InvalidField("content", "Content is not valid for host file mounts.")
		}
		host, err := hostFilePath(in.Text("fs_path"), "host file source path")
		var mount string
		if err == nil {
			mount, err = storages.MountPath(in.Text("mount_path"), "host file destination path")
		}
		if err != nil {
			return nil, apiwrite.InvalidField("mount_path", err.Error())
		}
		return attributes(host, mount, "content", nil, "is_directory", false, "is_host_file", true), nil
	}
	mount, err := storages.MountPath(in.Text("mount_path"), "file storage path")
	if err != nil {
		return nil, apiwrite.InvalidField("mount_path", err.Error())
	}
	// The mount path has no ".." here, so it stays inside the directory.
	host := directory + mount
	if len(mount) == 1 {
		host = directory
	}
	if in.Filled("fs_path") {
		if host, err = storages.HostPath(directory, in.Text("fs_path"), "file storage source path"); err != nil {
			return nil, apiwrite.InvalidField("fs_path", err.Error())
		}
		if err := t.checkHostPath(attributes(host, ""), owner); err != nil {
			return nil, err
		}
	}
	if in.Filled("content") {
		if err := t.deployOnly(writesContent); err != nil {
			return nil, err
		}
	}
	return attributes(host, mount, "content", in.Get("content"), "is_directory", false), nil
}

// checkHostPath needs the deploy permission for a path outside the resource directory, and then checks symbolic links
// on the server.
func (t *target) checkHostPath(attributes *apiwrite.Map, owner *apiwrite.Record) error {
	rec := t.call.New(fileKind)
	if err := rec.Fill(attributes); err != nil {
		return err
	}
	file, err := t.file(rec, owner)
	if err != nil {
		return err
	}
	outside := file.IsOutside()
	if outside {
		if err := t.deployOnly(writesOutside); err != nil {
			return err
		}
	}
	if outside && file.IsDirectory {
		return nil
	}
	server, err := t.server()
	if err != nil {
		return err
	}
	if err := t.call.Commit(); err != nil {
		return err
	}
	files, path := file.On(server), file.FsPath
	if outside {
		err = files.AssertNoSymlink(t.call.Ctx, path)
	} else {
		err = files.AssertConfined(t.call.Ctx, storages.Workdir(t.Record), path)
	}
	if err != nil {
		return apiwrite.InvalidField("fs_path", err.Error())
	}
	return nil
}

func (t *target) server() (*remote.Server, error) {
	owner, err := envvars.OwnerOf(t.call.Unit, t.Record)
	if err != nil {
		return nil, err
	}
	if owner.Server == nil {
		return nil, errNoServer
	}
	return remote.LoadServer(t.call.Ctx, t.call.Tx, *owner.Server)
}

// Update is update_storage().
func Update(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		t, err := find(c, kind, "update")
		if err != nil {
			return nil, err
		}
		if err := validate(in, false, false); err != nil {
			return nil, err
		}
		s, err := t.requested(in)
		if err != nil {
			return nil, err
		}
		if err := t.change(in, s); err != nil {
			return nil, err
		}
		if err := c.Save(s.Record); err != nil {
			return nil, err
		}
		if s.isFile() && slices.Contains(s.Changed, "content") {
			storages.Write(c.Unit, s.ID())
		}
		if err := t.audit("updated", "storage_uuid", s.UUID(), "storage_id", s.ID(), "storage_type", in.Get("type"), "mount_path", s.Get("mount_path")); err != nil {
			return nil, err
		}
		return apiwrite.JSON(200, t.show(s.Record))
	}
}

func (t *target) requested(in apiwrite.Input) (*storage, error) {
	uuid, id := in.Get("uuid"), in.Get("id")
	if !apiwrite.Bool(uuid) && !apiwrite.Bool(id) {
		return nil, apiwrite.InvalidField("uuid", "Either uuid or id is required.")
	}
	kind := fileKind
	if in.Text("type") == "persistent" {
		kind = volumeKind
	}
	if apiwrite.Bool(uuid) {
		return t.storage("uuid", apiwrite.String(uuid), kind)
	}
	if uuid != nil {
		id = uuid
	}
	return t.storage("id", apiwrite.Int(id), kind)
}

func (t *target) change(in apiwrite.Input, s *storage) error {
	if s.isFile() && t.kind != "database" && isDetached(s.Record) {
		return apiwrite.FailMessage(422, "This file storage is not in the Docker Compose file anymore and cannot be updated. You can delete it: its files on the server stay.")
	}
	readOnly, err := t.isReadOnly(s)
	if err != nil {
		return err
	}
	var requested []any
	for _, field := range []string{"name", "mount_path", "content"} {
		if in.Has(field) {
			requested = append(requested, field)
		}
	}
	if readOnly && len(requested) > 0 {
		return apiwrite.Fail(422, apiwrite.M(
			"message", "This storage is read-only (managed by docker-compose or service definition). Only is_preview_suffix_enabled can be updated.",
			"read_only_fields", requested,
		))
	}
	fields := []string{"mount_path"}
	if s.isFile() {
		if err := wrongFields(in, "name"); err != nil {
			return err
		}
		host := apiwrite.Bool(s.Raw("is_host_file"))
		if in.Has("mount_path") && in.Get("mount_path") != s.Get("mount_path") {
			label := "file storage path"
			if host {
				label = "host file destination path"
			}
			mount, err := storages.MountPath(in.Text("mount_path"), label)
			if err != nil {
				return apiwrite.InvalidField("mount_path", err.Error())
			}
			in.Set("mount_path", mount)
		}
		if in.Has("content") && in.Get("content") != s.Get("content") {
			if !host {
				if err := t.deployOnly(writesContent); err != nil {
					return err
				}
			}
			switch {
			case apiwrite.Bool(s.Raw("is_directory")):
				return apiwrite.InvalidField("content", "Directory mounts do not have file content.")
			case host:
				return apiwrite.InvalidField("content", "Host file mounts are bind-only and cannot be edited.")
			case s.Get("content") == "[file too large to display]":
				return apiwrite.InvalidField("content", "File on server is too large to edit.")
			}
		}
		fields = append(fields, "content")
	} else if err := wrongFields(in, "content"); err != nil {
		return err
	}
	if !s.isFile() && in.Has("name") && in.Get("name") != s.Get("name") {
		if apiwrite.Bool(s.Raw("is_external")) {
			return apiwrite.InvalidField("name", "This is an existing Docker volume and cannot be renamed.")
		}
		shared, err := t.isShared(s)
		if err != nil {
			return err
		}
		if shared {
			return apiwrite.InvalidField("name", "This volume is connected to a SQLite database. Unlink it on the SQLite database page to rename it.")
		}
	}
	if in.Has("is_preview_suffix_enabled") {
		if err := s.Set("is_preview_suffix_enabled", in.Get("is_preview_suffix_enabled")); err != nil {
			return err
		}
	}
	if !s.isFile() && in.Has("name") {
		if err := s.Set("name", in.Get("name")); err != nil {
			return err
		}
		if err := t.hasDuplicateName(s.Record); err != nil {
			return err
		}
	}
	for _, field := range fields {
		if in.Has(field) {
			if err := s.Set(field, in.Get(field)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Delete is delete_storage().
func Delete(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		t, err := find(c, kind, "delete")
		if err != nil {
			return nil, err
		}
		s, err := t.storage("uuid", c.Param("storage_uuid"), volumeKind, fileKind)
		if err != nil {
			return nil, err
		}
		readOnly, err := t.isReadOnly(s)
		if err != nil {
			return nil, err
		}
		if s.isFile() && readOnly {
			return nil, apiwrite.FailMessage(422, "This storage is read-only (managed by docker-compose or service definition) and cannot be deleted.")
		}
		if !s.isFile() {
			shared, err := t.isShared(s)
			if err != nil {
				return nil, err
			}
			if shared && kind != "database" {
				return nil, apiwrite.FailMessage(422, "This volume is connected to a SQLite database. Unlink it on the SQLite database page.")
			}
			if shared {
				return nil, apiwrite.FailMessage(422, "This volume is mounted by an application. Unlink it on the SQLite database page first.")
			}
			if t.composeVolumes() {
				managed, err := t.managedVolume(s)
				if err != nil {
					return nil, err
				}
				if managed {
					return nil, apiwrite.FailMessage(422, "This volume is managed by the current Docker Compose file.")
				}
			}
		}
		backups, err := models.Exists[models.ScheduledVolumeBackup](c.Ctx, "backupable_type=$1 AND backupable_id=$2", s.Model.Class, s.ID())
		if err != nil {
			return nil, err
		}
		storageType, name := "persistent", "volume"
		if s.isFile() {
			storageType, name = "file", "directory"
		}
		if backups {
			return nil, apiwrite.FailMessage(422, "Delete this "+name+" backup schedule and its archives before deleting the "+name+".")
		}
		deleted := false
		if s.isFile() {
			in, err := c.All()
			if err != nil {
				return nil, err
			}
			file, err := t.file(s.Record, s.owner)
			if err != nil {
				return nil, err
			}
			deleted = deleteFiles(in, file)
			if deleted {
				if err := file.Delete(); err != nil {
					return nil, err
				}
			}
		}
		mount := s.Get("mount_path")
		if err := c.Delete(s.Record); err != nil {
			return nil, err
		}
		if err := t.audit("deleted", "storage_uuid", c.Param("storage_uuid"), "storage_type", storageType, "mount_path", mount, "deleted_from_server", deleted); err != nil {
			return nil, err
		}
		return apiwrite.Message(200, "Storage deleted.")
	}
}

// isShared is isSharedWithAnotherResource().
func (t *target) isShared(s *storage) (bool, error) {
	volume, err := models.Of[models.LocalPersistentVolume](s.Record)
	if err != nil {
		return false, err
	}
	return storages.IsShared(t.call.Unit, s.owner, volume, t.call.P.TeamID)
}

// Keep the volume when the Compose declaration cannot be resolved.
func (t *target) managedVolume(s *storage) (bool, error) {
	if t.kind == "service" {
		state, err := composestore.LoadService(t.call.Unit, t.Record)
		if err != nil {
			return false, err
		}
		if part := state.Part(s.owner); part != nil {
			for _, v := range part.Volumes {
				if int64(v.ID) == s.ID() {
					entry := state.State.VolumeEntry(part, v)
					return entry.Declared && !entry.IgnoresDriverOptions, nil
				}
			}
		}
	} else {
		state, err := composestore.LoadApplication(t.call.Unit, t.Record)
		if err != nil {
			return false, err
		}
		for _, v := range state.State.Volumes {
			if int64(v.ID) == s.ID() {
				entry := state.State.VolumeEntry(v, t.Text("compose_parsing_version"))
				return entry.Declared && !entry.IgnoresDriverOptions, nil
			}
		}
	}
	return true, nil
}

func deleteFiles(in apiwrite.Input, file *storages.File) bool {
	return in.Boolean("delete_files", true) && !file.IsDetached() && !file.IsHostFile && !file.IsOutside()
}
