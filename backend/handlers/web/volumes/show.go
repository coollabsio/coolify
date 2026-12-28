// Package volumes has the page and the form actions for the persistent storage of a resource: volumes, files and directories.
package volumes

import (
	"net/url"
	"slices"
	"strings"

	"app/handlers/web/backups"
	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/storages"
	"app/internal/webaction"
	"app/models"
)

const (
	tooLarge       = "[file too large to display]"
	maxFileContent = 5_242_880 // LocalFileVolume::MAX_CONTENT_SIZE
	configuration  = "/data/coolify/"

	directoryBackups = `scheduled_volume_backups WHERE backupable_type='App\Models\LocalFileVolume' AND backupable_id=$1`
	volumeBackups    = `scheduled_volume_backups WHERE backupable_type='App\Models\LocalPersistentVolume' AND backupable_id=$1`
)

// PersistentStorage is PersistentStorageSection.
var PersistentStorage = resources.Section{
	Component: "PersistentStorage",
	Props:     storageProps,
}

// mounts are the storages of one block: the resource of the page, or a part of its service.
type mounts struct {
	*resources.Page
	// owner is the resource of the page or the part of the service.
	owner *apiwrite.Record
	// key is "self", "application:<id>" or "database:<id>".
	key string
}

func (m *mounts) isPart() bool { return m.owner != m.Record }

func (m *mounts) isCompose() bool {
	return m.Type == "application" && m.Record.Text("build_pack") == "dockercompose"
}

// isManaged is ListResourceVolumes::isComposeOrService().
func (m *mounts) isManaged() bool { return m.isPart() || m.isCompose() }

func (m *mounts) volumes() ([]*models.LocalPersistentVolume, error) {
	return models.List[models.LocalPersistentVolume](m.Unit.Ctx, "id", "resource_type=$1 AND resource_id=$2", m.owner.Model.Class, m.owner.ID())
}

func (m *mounts) files() ([]*models.LocalFileVolume, error) {
	return models.List[models.LocalFileVolume](m.Unit.Ctx, "id", "resource_type=$1 AND resource_id=$2", m.owner.Model.Class, m.owner.ID())
}

func (m *mounts) file(volume *models.LocalFileVolume) *storages.File {
	return storages.New(m.Unit, volume, m.owner, m.Record)
}

// server is ResourceStorageMounts::server().
func (m *mounts) server() (*remote.Server, error) { return resourcepage.ServerOfPage(m.Page) }

// composeState is the Compose file of the page with its storages. Both are nil for a resource without one.
type composeState struct {
	application *composestore.Application
	service     *composestore.Service
}

func (p *composeState) load(page *resources.Page) (err error) {
	switch page.Type {
	case "application":
		p.application, err = composestore.LoadApplication(page.Unit, page.Record)
	case "service":
		p.service, err = composestore.LoadService(page.Unit, page.Record)
	}
	return err
}

func (p *composeState) storages(m *mounts) *compose.Storages {
	switch {
	case p.application != nil:
		return &p.application.State.Storages
	case p.service != nil:
		return &p.service.Part(m.owner).Storages
	}
	return nil
}

// entry tells how the Compose file uses a volume.
func (p *composeState) entry(m *mounts, volume *models.LocalPersistentVolume) compose.VolumeEntry {
	if from := p.storages(m); from != nil {
		if i := slices.IndexFunc(from.Volumes, func(v *compose.Volume) bool { return int64(v.ID) == volume.ID }); i >= 0 {
			if p.service != nil {
				return p.service.State.VolumeEntry(p.service.Part(m.owner), from.Volumes[i])
			}
			return p.application.State.VolumeEntry(from.Volumes[i], m.Record.Text("compose_parsing_version"))
		}
	}
	return compose.VolumeEntry{Declared: true}
}

// readOnly is LocalFileVolume::isReadOnlyVolume().
func (p *composeState) readOnly(m *mounts, file *models.LocalFileVolume) bool {
	from := p.storages(m)
	if from == nil || m.Record.Text("docker_compose_raw") == "" {
		return false
	}
	i := slices.IndexFunc(from.Files, func(f *compose.File) bool { return int64(f.ID) == file.ID })
	switch {
	case i < 0:
		return false
	case p.service != nil:
		return p.service.State.IsReadOnlyFile(p.service.Part(m.owner), from.Files[i], apiwrite.Int(m.Record.Raw("compose_parsing_version")) >= 4)
	}
	return p.application.State.IsReadOnlyFile(from.Files[i])
}

func storageProps(p *resources.Page) (inertia.Props, error) {
	blocks := []*mounts{{p, p.Record, "self"}}
	if p.Type == "service" {
		blocks = nil
		for _, kind := range []string{"application", "database"} {
			list, err := p.Unit.List("service_"+kind, "id", "service_id=$1 AND deleted_at IS NULL", p.Record.ID())
			if err != nil {
				return nil, err
			}
			for _, part := range list {
				blocks = append(blocks, &mounts{p, part, kind + ":" + apiwrite.String(part.ID())})
			}
		}
	}
	canUpdate, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	var create any
	if canUpdate && p.Type != "database" {
		if create, err = backups.VolumeForm(p); err != nil {
			return nil, err
		}
	}
	state := &composeState{}
	if err := state.load(p); err != nil {
		return nil, err
	}
	props := []inertia.Props{}
	for _, m := range blocks {
		block, err := m.block(state, canUpdate, create)
		if err != nil {
			return nil, err
		}
		props = append(props, block)
	}
	order := []string{"addVolume", "addFile", "addHostFile", "addDirectory", "updateVolume", "previewSuffix", "deleteVolume", "existingVolumes"}
	if p.Type != "database" {
		order = append(order, "volumeUsage")
	}
	order = append(order, "saveFile", "fileSettings", "convertFile", "loadFile", "deleteFile", "useVariablePath")
	return inertia.P("isService", p.Type == "service", "blocks", props, "urls", resourcepage.Links(p, "persistent-storage.", map[string]string{
		"addVolume": "add-volume", "addFile": "add-file", "addHostFile": "add-host-file", "addDirectory": "add-directory",
		"updateVolume": "volume-update", "previewSuffix": "volume-preview-suffix", "deleteVolume": "volume-delete",
		"existingVolumes": "existing-volumes", "volumeUsage": "volume-usage",
		"saveFile": "file-save", "fileSettings": "file-settings", "convertFile": "file-convert",
		"loadFile": "file-load", "deleteFile": "file-delete", "useVariablePath": "file-variable-path",
	}, order...)), nil
}

func (m *mounts) block(state *composeState, canUpdate bool, create any) (inertia.Props, error) {
	volumes, err := m.volumes()
	if err != nil {
		return nil, err
	}
	saved, err := m.files()
	if err != nil {
		return nil, err
	}
	files, directories := []inertia.Props{}, []inertia.Props{}
	for _, volume := range saved {
		props, err := m.fileProps(state, volume, canUpdate)
		if err != nil {
			return nil, err
		}
		if volume.IsDirectory {
			directories = append(directories, props)
		} else {
			files = append(files, props)
		}
	}
	rows, sourced, err := m.volumeRows(state, volumes, canUpdate)
	if err != nil {
		return nil, err
	}
	external, err := m.externalVolumes(state)
	if err != nil {
		return nil, err
	}
	name, uuid := m.owner.Text("name"), m.owner.UUID()
	isApplication := m.Type == "application"
	gitBased, tab := isApplication && m.GitBased(), "volumes"
	hasRepository := gitBased && !apiwrite.Blank(m.Record.Raw("git_repository"))
	switch {
	case len(volumes) > 0:
	case len(files) > 0:
		tab = "files"
	case len(directories) > 0:
		tab = "directories"
	}
	key, title, section, hostPath := m.Type+"-"+apiwrite.String(m.owner.ID()), "Persistent storage", "storage-mounts-section", any(storages.Workdir(m.Record))
	if m.isPart() {
		key, title, section, hostPath = strings.ReplaceAll(m.key, ":", "-"), apiwrite.Headline(name), "storage-service-"+uuid, nil
	}
	var unavailable any
	if isApplication {
		if reason, err := m.unavailable(); err != nil {
			return nil, err
		} else if reason != "" {
			unavailable = reason
		}
	}
	directory := configuration + "applications/" + uuid
	source := directory
	if m.Type == "database" {
		source = configuration + "databases/" + uuid
	}
	backupURL := any(nil)
	backups := !isApplication && m.owner.Model.Type != "service_application" && (&backups.DatabasePage{Page: m.Page, Database: m.owner}).Supported()
	if backups && canUpdate {
		backupURL = m.Path("database.backups.schedules.create", "uuid", uuid)
	}
	hasBackupAction := m.Type != "database"
	if !hasBackupAction {
		create = nil
	}
	return inertia.P("target", m.key, "key", key, "uuid", uuid, "title", title, "sectionId", section,
		"isApplicationOrDatabase", !m.isPart(), "isApplication", isApplication, "isGitBased", gitBased, "isCompose", m.isCompose(),
		"filePreviewSuffix", hasRepository, "canUpdate", canUpdate, "canAdd", !m.isPart() && !m.isCompose() && canUpdate,
		"volumeUnavailableReason", unavailable, "hostPath", hostPath, "defaultVolumeName", defaultVolumeName(name),
		"defaultDirectorySource", source, "directoryPlaceholder", directory+"/etc/nginx",
		"counts", inertia.P("volumes", len(volumes), "files", len(files), "directories", len(directories)), "defaultTab", tab,
		"volumes", inertia.P(
			"supportsPreviewSuffix", hasRepository && !(m.isCompose() && apiwrite.Int(m.Record.Raw("compose_parsing_version")) < 3),
			"showActionsColumn", canUpdate, "showBackupAction", hasBackupAction, "isComposeOrService", m.isManaged(), "hasSourcePaths", sourced,
			"isBackupSolutionAvailable", backups, "databaseBackupUrl", backupURL, "rows", rows),
		"files", files, "directories", directories, "externalVolumes", external, "backupCreate", create), nil
}

// defaultVolumeName is ResourceStorageMounts::defaultVolumeName().
func defaultVolumeName(name string) string {
	if name = php.Slug(name); !php.Truthy(name) {
		name = "volume"
	}
	return name + "-data"
}

// unavailable is Application::persistentStorageUnavailableReason().
func (m *mounts) unavailable() (string, error) {
	found, err := m.Unit.Exists("additional_destinations a JOIN servers s ON s.id=a.server_id WHERE a.application_id=$1 AND s.deleted_at IS NULL", m.Record.ID())
	if !found {
		return "", err
	}
	return "Applications that use multiple servers cannot have persistent storage because volumes are not shared between servers.", err
}

// isStale tells whether the user can delete the entry of a volume that the Compose file does not mount.
func (m *mounts) isStale(entry compose.VolumeEntry) bool {
	return m.isManaged() && !entry.IgnoresDriverOptions && !entry.Declared
}

// volumeRows is ListResourceVolumes without the containers. sourced tells whether a volume has a path on the server.
func (m *mounts) volumeRows(state *composeState, volumes []*models.LocalPersistentVolume, canUpdate bool) (rows []inertia.Props, sourced bool, err error) {
	rows = []inertia.Props{}
	total, err := m.countBackups()
	if err != nil {
		return nil, false, err
	}
	for _, volume := range volumes {
		var entry compose.VolumeEntry
		if m.isManaged() {
			entry = state.entry(m, volume)
		}
		shared, err := storages.IsShared(m.Unit, m.owner, volume, m.TeamID)
		if err != nil {
			return nil, false, err
		}
		sqlite, err := m.sqlite(volume)
		if err != nil {
			return nil, false, err
		}
		backup, err := m.volumeBackup(volume, total)
		if err != nil {
			return nil, false, err
		}
		if !apiwrite.Blank(volume.HostPath) {
			sourced = true
		}
		rows = append(rows, inertia.P("id", volume.ID, "name", volume.Name, "mountPath", volume.MountPath,
			"savedName", volume.Name, "savedMountPath", volume.MountPath,
			"isPreviewSuffixEnabled", volume.IsPreviewSuffixEnabled, "isReadOnly", m.isManaged() || !canUpdate,
			"isShared", shared, "isExternal", volume.IsExternal,
			"canDeleteStale", canUpdate && m.isStale(entry), "canDeleteToApplyDriverOptions", canUpdate && entry.IgnoresDriverOptions,
			"replacedExternalVolume", entry.ReplacedExternal, "replacedHostPath", entry.ReplacedHostPath,
			"ignoresDriverOptions", entry.IgnoresDriverOptions, "usedByContainers", []string{},
			"hostPath", volume.HostPath, "sqlite", sqlite, "backup", backup))
	}
	return rows, sourced, nil
}

// countBackups counts the schedules of the volumes and directories of the block.
func (m *mounts) countBackups() (count int64, err error) {
	err = m.Unit.Tx.QueryRowContext(m, `SELECT count(*) FROM scheduled_volume_backups b WHERE
 b.backupable_type='App\Models\LocalPersistentVolume' AND b.backupable_id IN (SELECT id FROM local_persistent_volumes WHERE resource_type=$1 AND resource_id=$2)
 OR b.backupable_type='App\Models\LocalFileVolume' AND b.backupable_id IN (SELECT id FROM local_file_volumes WHERE resource_type=$1 AND resource_id=$2 AND is_directory AND NOT is_host_file)`,
		m.owner.Model.Class, m.owner.ID()).Scan(&count)
	return count, err
}

func (m *mounts) schedule(where string, storage int64) (*models.ScheduledVolumeBackup, error) {
	_, where, _ = strings.Cut(where, " WHERE ")
	return models.First[models.ScheduledVolumeBackup](m.Unit.Ctx, "id", where, storage)
}

func (m *mounts) volumeBackup(volume *models.LocalPersistentVolume, total int64) (inertia.Props, error) {
	none := inertia.P("enabled", false, "s3", false, "url", nil)
	if m.Type == "database" {
		return none, nil
	}
	backup, err := m.schedule(volumeBackups, volume.ID)
	if err != nil || backup == nil || !backup.Enabled {
		return none, err
	}
	prefix := "project.application.backup."
	if m.isPart() {
		prefix = "project.service.volume-backups."
	}
	return inertia.P("enabled", true, "s3", backup.SaveS3, "url", m.scheduleURL(prefix, backup, total > 1, volume.Name)), nil
}

// scheduleURL opens the schedule, or the list with a search when the resource has more schedules.
func (m *mounts) scheduleURL(prefix string, backup *models.ScheduledVolumeBackup, isList bool, search string) string {
	if isList {
		return m.RouteURL(prefix+"index", m.Place.Parameters()...) + "?search=" + strings.ReplaceAll(url.QueryEscape(search), "+", "%20")
	}
	return m.RouteURL(prefix+"show", m.Place.Parameters("backup_uuid", backup.UUID)...)
}

// sqlite is the link of the SQLite database whose volume the application mounts.
func (m *mounts) sqlite(volume *models.LocalPersistentVolume) (any, error) {
	if volume.StandaloneSqliteID == nil {
		return nil, nil
	}
	database, err := models.Find[models.StandaloneSqlite](m.Unit.Ctx, *volume.StandaloneSqliteID)
	if err != nil || database == nil {
		return nil, err
	}
	var project, environment string
	err = m.Unit.Tx.QueryRowContext(m, "SELECT p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", database.EnvironmentID).Scan(&project, &environment)
	if webaction.IsMissing(err) {
		return inertia.P("name", database.Name, "href", nil), nil
	}
	if err != nil {
		return nil, err
	}
	return inertia.P("name", database.Name, "href",
		m.RouteURL("project.database.configuration", "project_uuid", project, "environment_uuid", environment, "database_uuid", database.UUID)), nil
}

// externalVolumes is ResourceStorageMounts::externalVolumes().
func (m *mounts) externalVolumes(state *composeState) ([]inertia.Props, error) {
	var list []compose.ExternalMount
	var err error
	switch {
	case m.isPart():
		list, err = state.service.State.ExternalMounts(state.service.Part(m.owner))
	case m.isCompose() && apiwrite.Int(m.Record.Raw("compose_parsing_version")) >= 3:
		list, err = state.application.State.ExternalMounts()
	}
	props := []inertia.Props{}
	for _, mount := range list {
		props = append(props, inertia.P("key", mount.Key, "dockerName", mount.DockerName, "service", mount.Service, "mountPaths", mount.MountPaths))
	}
	return props, err
}

// savedVersion is FileStorageMount::savedVersion().
func (m *mounts) savedVersion(file *models.LocalFileVolume) string {
	content := phpvalue.Plain(file.ContentText(m.Unit.Crypt))
	return inertia.Hash128([]byte(php.EncodeJSON(php.List(content, file.IsBasedOnGit, file.IsPreviewSuffixEnabled))))
}

// isTooLarge tells that Coolify did not store the content of the file.
func (m *mounts) isTooLarge(file *models.LocalFileVolume) bool {
	return file.Content.Text(m.Unit.Crypt) == tooLarge
}

// fileProps is PersistentStorageSection::fileMount().
func (m *mounts) fileProps(state *composeState, volume *models.LocalFileVolume, canUpdate bool) (inertia.Props, error) {
	file, path := m.file(volume), volume.FsPath
	isDirectory, detached, readOnly := volume.IsDirectory, volume.IsDetached(), state.readOnly(m, volume)
	shown := path
	for _, directory := range file.Directories() {
		if rest, ok := strings.CutPrefix(path, directory+"/"); ok {
			shown = "./" + rest
			break
		}
	}
	content := phpvalue.Plain(volume.ContentText(m.Unit.Crypt))
	if isDirectory {
		content = nil
	} else if text, _ := content.(string); len(text) > maxFileContent {
		content = tooLarge
	}
	keepsPath := !detached && !apiwrite.Blank(volume.VariableFsPath)
	var newPath any
	if source := phpvalue.OrEmpty(volume.VariableFsPath); keepsPath {
		if state.application != nil {
			newPath = state.application.State.VariablePath(source)
		} else if state.service != nil {
			newPath = state.service.State.VariablePath(source)
		}
	}
	preserves := false
	if m.Type == "application" {
		settings, err := m.Settings()
		if err != nil {
			return nil, err
		}
		preserves = settings != nil && settings.IsPreserveRepositoryEnabled
	}
	backup, url, err := m.directoryBackup(volume, isDirectory)
	if err != nil {
		return nil, err
	}
	var visible any
	if canUpdate {
		visible = content
	}
	actions, boxes := deletionTexts(file)
	lower := strings.ToLower(path)
	return inertia.P("id", volume.ID, "fsPath", path, "confirmationPath", strings.TrimPrefix(path, "."), "mountPath", volume.MountPath,
		"isDirectory", isDirectory, "isHostFile", volume.IsHostFile, "isTooLarge", content == any(tooLarge), "isBinary", content == any("[binary file]"),
		"isBasedOnGit", volume.IsBasedOnGit, "isPreviewSuffixEnabled", volume.IsPreviewSuffixEnabled,
		"isReadOnly", readOnly || content == any(tooLarge) || detached, "isDetachedFromCompose", detached, "isPreserveRepository", preserves,
		"content", visible, "variableFsPath", volume.VariableFsPath, "displaySourcePath", shown, "keepsHostPath", keepsPath, "newHostPath", newPath,
		"loadedVersion", m.savedVersion(volume), "hasEnabledBackup", backup, "backupUrl", url, "deletionActions", actions, "deletionCheckboxes", boxes,
		"isYamlFile", strings.HasSuffix(lower, ".yml") || strings.HasSuffix(lower, ".yaml")), nil
}

// directoryBackup is FileStorageMount::backupStatus().
func (m *mounts) directoryBackup(volume *models.LocalFileVolume, isDirectory bool) (enabled bool, url any, err error) {
	if !isDirectory {
		return false, nil, nil
	}
	backup, err := m.schedule(directoryBackups, volume.ID)
	if err != nil || backup == nil || !backup.Enabled {
		return false, nil, err
	}
	switch m.owner.Model.Type {
	case "service_database":
		return true, m.RouteURL("project.service.database.backups", m.Place.Parameters("stack_service_uuid", m.owner.UUID())...), nil
	case "application":
		total, err := m.countBackups()
		if err != nil {
			return false, nil, err
		}
		others := total
		if !volume.IsHostFile {
			others--
		}
		return true, m.scheduleURL("project.application.backup.", backup, others > 0, volume.FsPath), nil
	}
	return false, nil, nil
}

// canDeleteFromServer is FileStorageMount::canDeleteFromServer().
func canDeleteFromServer(file *storages.File) bool {
	return !file.IsDetached() && !file.IsHostFile && !file.IsOutside()
}

// deletionTexts is FileStorageMount::deletionTexts().
func deletionTexts(file *storages.File) (actions []string, boxes []inertia.Props) {
	actions, boxes = []string{}, []inertia.Props{}
	kind, label := "file", "The selected file will be permanently deleted from the server."
	if file.IsDirectory {
		kind, label = "directory", "The selected directory and all its contents will be permanently deleted from the server."
	}
	switch {
	case file.IsDetached():
	case file.IsHostFile:
		actions = append(actions, "The mount will be removed from the container.")
	default:
		actions = append(actions, "The selected "+kind+" will be permanently deleted from the container.")
	}
	if canDeleteFromServer(file) {
		return actions, append(boxes, inertia.P("id", "permanently_delete", "label", label))
	}
	return append(actions, "Only the mount configuration will be removed. The "+kind+" at "+file.FsPath+" is not deleted on the server."), boxes
}

func (m *mounts) auditVolume(action string, volume *models.LocalPersistentVolume, extra ...any) error {
	return m.audit(action, append([]any{"storage_uuid", volume.UUID, "storage_id", volume.ID, "storage_type", "persistent", "storage_name", volume.Name,
		"mount_path", volume.MountPath, "host_path", volume.HostPath}, extra...)...)
}

func (m *mounts) auditFile(action string, file *models.LocalFileVolume, extra ...any) error {
	kind := "file"
	if file.IsHostFile {
		kind = "host_file"
	} else if file.IsDirectory {
		kind = "directory"
	}
	return m.audit(action, append([]any{"storage_uuid", file.UUID, "storage_id", file.ID, "storage_type", kind, "storage_name", nil,
		"mount_path", file.MountPath, "host_path", file.FsPath}, extra...)...)
}

// audit is auditStorageChange().
func (m *mounts) audit(action string, storage ...any) error {
	kind, context := m.Type, []any{"team_id", m.TeamID}
	switch m.Type {
	case "service":
		context = append(context, "service_uuid", m.Record.UUID(), "service_name", m.Record.Get("name"), m.owner.Model.Type+"_uuid", m.owner.UUID(), m.owner.Model.Type+"_name", m.owner.Get("name"))
	default:
		context = append(context, kind+"_uuid", m.owner.UUID(), kind+"_name", m.owner.Get("name"))
	}
	return m.Unit.Audit("ui."+kind+".storage_"+action, apiwrite.M(append(context, storage...)...))
}
