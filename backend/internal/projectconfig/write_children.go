package projectconfig

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/export"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sqltext"
	storagespkg "app/internal/storages"
	"app/models"

	"go.laravel.com/str"
)

// writer writes the resources of a file. refs are the values of the resource.<key>.<property> references.
type writer struct {
	*Context
	refs map[string]string
}

// rowsByName are the stored rows by their key in the file. take leaves the rows that the file no longer has.
type rowsByName[T any] struct {
	names []string
	rows  map[string]*T
}

func byName[T any](rows []*T, name func(*T) string) *rowsByName[T] {
	all := &rowsByName[T]{rows: map[string]*T{}}
	for _, row := range rows {
		key := name(row)
		if all.rows[key] == nil {
			all.names = append(all.names, key)
		}
		all.rows[key] = row
	}
	return all
}

func (r *rowsByName[T]) take(name string) *T {
	row := r.rows[name]
	delete(r.rows, name)
	return row
}

func (r *rowsByName[T]) rest() []*T {
	var rows []*T
	for _, name := range r.names {
		if row := r.rows[name]; row != nil {
			rows = append(rows, row)
		}
	}
	return rows
}

// or is $value ?? $standard.
func or(value, standard any) any {
	if value == nil {
		return standard
	}
	return value
}

const volumeClass = `App\Models\LocalPersistentVolume`

func owned[T models.Model](w *writer, prefix sqltext.SQL, owner *apiwrite.Record) ([]*T, error) {
	return models.List[T](w.Ctx, "id", prefix+"_type=$1 AND "+prefix+"_id=$2", owner.Model.Class, owner.ID())
}

func ownedBy(prefix string, owner *apiwrite.Record) *apiwrite.Map {
	return apiwrite.M(prefix+"_type", owner.Model.Class, prefix+"_id", owner.ID())
}

// store saves a new row or a changed one.
func (w *writer) store(row *apiwrite.Record, attributes *apiwrite.Map) error {
	if err := row.Fill(attributes); err != nil {
		return err
	}
	return w.Save(row)
}

// upsert changes the row. Without one, it creates a row with the attributes of its identity first.
func upsert[T models.Model](w *writer, row *T, identity, attributes *apiwrite.Map) (*T, error) {
	if row != nil {
		return row, models.Update(w.Ctx, row, attributes)
	}
	for _, field := range attributes.Keys() {
		identity.Set(field, attributes.Get(field))
	}
	return models.Create[T](w.Ctx, identity)
}

func deleteAll[T models.Model](w *writer, rows []*T) error {
	for _, row := range rows {
		if err := models.Delete(w.Ctx, row); err != nil {
			return err
		}
	}
	return nil
}

// write writes the records of one child key of a resource, except its storage backups.
func (w *writer) child(key string, owner *apiwrite.Record, desired any) error {
	switch key {
	case "env":
		return w.env(owner, desired)
	case "storages":
		return w.storages(owner, desired)
	case "files":
		return w.files(owner, desired)
	case "scheduled_tasks":
		return w.tasks(owner, desired)
	case "backups":
		return w.backups(owner, desired)
	case "tags":
		return w.tags(owner, desired)
	case "secret_manager":
		return w.secretManager(owner, desired)
	}
	return nil
}

func (w *writer) storages(owner *apiwrite.Record, desired any) error {
	rows, err := owned[models.LocalPersistentVolume](w, "resource", owner)
	if err != nil {
		return err
	}
	existing := byName(rows, func(row *models.LocalPersistentVolume) string { return export.VolumeKey(owner.UUID(), row.Name) })
	for _, e := range entries(desired) {
		volume, name := existing.take(e.key), owner.UUID()+"-"+e.key
		if volume != nil {
			name = volume.Name
		}
		if _, err := upsert(w, volume, ownedBy("resource", owner), apiwrite.M("name", or(get(e.value, "volume_name"), name), "mount_path", get(e.value, "mount"), "host_path", get(e.value, "host_path"),
			"is_preview_suffix_enabled", or(get(e.value, "preview_suffix"), true), "is_external", or(get(e.value, "external"), false))); err != nil {
			return err
		}
	}
	standard := export.Volumes(strings.TrimPrefix(owner.Model.Type, "standalone_"))
	return deleteAll(w, slices.DeleteFunc(existing.rest(), func(row *models.LocalPersistentVolume) bool {
		return slices.Contains(standard, export.VolumeKey(owner.UUID(), row.Name))
	}))
}

func (w *writer) files(owner *apiwrite.Record, desired any) error {
	rows, err := w.List("local_file_volume", "id", "resource_type=$1 AND resource_id=$2 AND NOT is_based_on_git", owner.Model.Class, owner.ID())
	if err != nil {
		return err
	}
	existing := byName(rows, func(row *apiwrite.Record) string { return row.Text("mount_path") })
	for _, e := range entries(desired) {
		mount, err := storagespkg.MountPath(e.key, "file mount path")
		if err != nil {
			return err
		}
		file := existing.take(mount)
		if file == nil {
			file = w.New("local_file_volume")
			if err := file.Fill(ownedBy("resource", owner)); err != nil {
				return err
			}
			if err := file.Fill(apiwrite.M("mount_path", mount, "fs_path", storagespkg.Workdir(owner)+strings.TrimRight(mount, "/"))); err != nil {
				return err
			}
		}
		directory, onHost := truthy(get(e.value, "is_directory")), truthy(get(e.value, "is_host_file"))
		content := get(e.value, "content")
		if directory {
			content = nil
		}
		if err := file.Fill(apiwrite.M("is_directory", directory, "content", content, "is_host_file", onHost, "chown", get(e.value, "chown"),
			"chmod", get(e.value, "chmod"), "is_preview_suffix_enabled", or(get(e.value, "preview_suffix"), true))); err != nil {
			return err
		}
		changed := file.Exists && slices.ContainsFunc(file.Dirty(), func(field string) bool {
			return slices.Contains([]string{"content", "is_directory", "chown", "chmod"}, field)
		})
		if err := w.Save(file); err != nil {
			return err
		}
		if changed && !onHost {
			storagespkg.Write(w.Unit, file.ID())
		}
	}
	for _, file := range existing.rest() {
		if err := w.Delete(file); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) tasks(owner *apiwrite.Record, desired any) error {
	column := sqltext.Name(owner.Model.Type) + "_id"
	rows, err := models.List[models.ScheduledTask](w.Ctx, "id", column+"=$1", owner.ID())
	if err != nil {
		return err
	}
	existing := byName(rows, func(row *models.ScheduledTask) string { return row.Name })
	for _, e := range entries(desired) {
		if _, err := upsert(w, existing.take(e.key), apiwrite.M("name", e.key), apiwrite.M(string(column), owner.ID(), "team_id", w.Link.Team, "command", get(e.value, "command"), "frequency", get(e.value, "frequency"),
			"container", get(e.value, "container"), "timeout", or(get(e.value, "timeout"), int64(300)), "enabled", or(get(e.value, "enabled"), true),
			"use_shell", or(get(e.value, "use_shell"), true))); err != nil {
			return err
		}
	}
	return deleteAll(w, existing.rest())
}

// backups writes the database backups. The file has no names for them, so the position selects the row.
func (w *writer) backups(owner *apiwrite.Record, desired any) error {
	rows, err := owned[models.ScheduledDatabaseBackup](w, "database", owner)
	if err != nil {
		return err
	}
	list := entries(desired)
	for i, e := range list {
		attributes := apiwrite.M("team_id", w.Link.Team, "s3_storage_id", nil)
		if name := get(e.value, "s3_storage"); name != nil {
			storage, _, err := w.credential("s3_storage", apiwrite.String(name))
			if err != nil {
				return err
			}
			if storage != nil {
				attributes.Set("s3_storage_id", storage.ID())
			}
		}
		for _, o := range databaseBackup {
			attributes.Set(o.column, or(get(e.value, o.key), o.standard))
		}
		var backup *models.ScheduledDatabaseBackup
		if i < len(rows) {
			backup = rows[i]
		}
		if _, err := upsert(w, backup, ownedBy("database", owner), attributes); err != nil {
			return err
		}
	}
	return deleteAll(w, rows[min(len(list), len(rows)):])
}

func (w *writer) tags(owner *apiwrite.Record, desired any) error {
	ids := []int64{}
	for _, name := range texts(cast(desired)) {
		tag, err := models.FirstOwned[models.Tag](w.Ctx, w.Link.Team, "id", "name=$2", name)
		if err != nil {
			return err
		}
		if tag == nil {
			if err := w.AsSavepoint(func() (err error) {
				tag, err = models.Create[models.Tag](w.Ctx, apiwrite.M("name", name, "team_id", w.Link.Team))
				return err
			}); err != nil {
				return err
			}
		}
		ids = append(ids, tag.ID)
	}
	if _, err := w.Tx.ExecContext(w.Ctx, "DELETE FROM taggables WHERE taggable_id=$1 AND taggable_type=$2 AND NOT tag_id=ANY($3)", owner.ID(), owner.Model.Class, ids); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := w.Tx.ExecContext(w.Ctx, "INSERT INTO taggables(tag_id,taggable_id,taggable_type) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", id, owner.ID(), owner.Model.Class); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) secretManager(owner *apiwrite.Record, desired any) error {
	sources := sourcesOf(desired)
	tokens := make(map[string]int64, len(sources))
	names := []string{}
	for _, s := range sources {
		token, _, err := w.credential("integration_token", s.token)
		if err != nil {
			return err
		}
		if token == nil {
			return fmt.Errorf(`Integration token "%s" not found.`, s.token)
		}
		allowed, err := w.tokenAllowed(token.ID(), owner.Raw("environment_id"))
		if err != nil {
			return err
		}
		if !allowed {
			return fmt.Errorf(unavailableToken)
		}
		tokens[s.name] = token.ID()
		names = append(names, s.name)
	}
	if _, err := w.Tx.ExecContext(w.Ctx, "DELETE FROM secret_manager_links WHERE resourceable_type=$1 AND resourceable_id=$2 AND NOT name=ANY($3)", owner.Model.Class, owner.ID(), names); err != nil {
		return err
	}
	links, err := owned[models.SecretManagerLink](w, "resourceable", owner)
	if err != nil {
		return err
	}
	existing := byName(links, func(row *models.SecretManagerLink) string { return row.Name })
	for _, s := range sources {
		settings := apiwrite.M()
		for _, e := range s.settings {
			if apiwrite.Filled(e.value) {
				settings.Set(e.key, e.value)
			}
		}
		attributes := apiwrite.M("integration_token_id", tokens[s.name], "settings", nil)
		if settings.Len() > 0 {
			attributes.Set("settings", settings)
		}
		identity := ownedBy("resourceable", owner)
		identity.Set("name", s.name)
		if _, err := upsert(w, existing.take(s.name), identity, attributes); err != nil {
			return err
		}
	}
	return nil
}

// additionalServers also stops the containers on the servers that no longer run the application. main is the server of
// the application.
func (w *writer) additionalServers(app, main int64, desired any) error {
	type network struct{ id, server int64 }
	var wanted []network
	for _, e := range cast(desired) {
		name := e.value
		if isArray(name) {
			name = get(name, "server")
		}
		servers, err := w.serversNamed(name)
		if err != nil {
			return err
		}
		if len(servers) == 0 {
			return fmt.Errorf(`Server "%s" not found.`, apiwrite.String(name))
		}
		where, args := sqltext.SQL("server_id=$1"), []any{servers[0].ID}
		if named := get(e.value, "destination"); named != nil {
			where, args = where+" AND network=$2", append(args, apiwrite.String(named))
		}
		found, err := models.List[models.StandaloneDocker](w.Ctx, "id", where, args...)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return fmt.Errorf(`No destination for server "%s".`, apiwrite.String(name))
		}
		wanted = append(wanted, network{found[0].ID, servers[0].ID})
	}
	rows, err := w.Tx.QueryContext(w.Ctx, "SELECT a.standalone_docker_id, a.server_id FROM additional_destinations a JOIN standalone_dockers d ON d.id=a.standalone_docker_id WHERE a.application_id=$1 ORDER BY a.id", app)
	if err != nil {
		return err
	}
	var before []network
	for rows.Next() {
		var n network
		if err := errors.Join(rows.Scan(&n.id, &n.server)); err != nil {
			rows.Close()
			return err
		}
		before = append(before, n)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	ids, kept := []int64{}, []int64{main}
	for _, n := range wanted {
		ids, kept = append(ids, n.id), append(kept, n.server)
	}
	if _, err := w.Tx.ExecContext(w.Ctx, "DELETE FROM additional_destinations WHERE application_id=$1 AND NOT standalone_docker_id=ANY($2)", app, ids); err != nil {
		return err
	}
	for i, n := range wanted {
		if slices.Contains(ids[:i], n.id) {
			continue
		}
		statement := sqltext.SQL("INSERT INTO additional_destinations(application_id, standalone_docker_id, server_id) VALUES($1,$2,$3)")
		if slices.ContainsFunc(before, func(old network) bool { return old.id == n.id }) {
			statement = "UPDATE additional_destinations SET server_id=$3 WHERE application_id=$1 AND standalone_docker_id=$2"
		}
		if _, err := w.Tx.ExecContext(w.Ctx, statement, app, n.id, n.server); err != nil {
			return err
		}
	}
	for _, n := range before {
		if slices.Contains(kept, n.server) {
			continue
		}
		kept = append(kept, n.server)
		server, err := remote.LoadServer(w.Ctx, w.Tx, n.server)
		if errors.Is(err, remote.ErrServerNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if server.Functional() {
			w.Dispatch(handoff.Job{Class: `App\Actions\Application\StopApplicationOneServer`, Args: handoff.Args{
				"application": handoff.Model("Application", app), "server": handoff.Model("Server", n.server),
			}})
		}
	}
	return nil
}

// backupVolumes are the volumes that can have a schedule, by their key in the file. The first row of a key has the schedule.
type backupVolumes struct {
	keys []string
	rows map[string][]*models.LocalPersistentVolume
}

func (w *writer) backupVolumes(owner *apiwrite.Record) (*backupVolumes, error) {
	owners := []*apiwrite.Record{owner}
	if owner.Model.Type == "service" {
		owners = nil
		for _, kind := range []string{"service_application", "service_database"} {
			parts, err := w.List(kind, "id", "service_id=$1", owner.ID())
			if err != nil {
				return nil, err
			}
			owners = append(owners, parts...)
		}
	}
	all := &backupVolumes{rows: map[string][]*models.LocalPersistentVolume{}}
	for _, one := range owners {
		volumes, err := owned[models.LocalPersistentVolume](w, "resource", one)
		if err != nil {
			return nil, err
		}
		for _, volume := range volumes {
			key := export.VolumeKey(owner.UUID(), volume.Name)
			if all.rows[key] == nil {
				all.keys = append(all.keys, key)
			}
			all.rows[key] = append(all.rows[key], volume)
		}
	}
	for _, rows := range all.rows {
		scheduled := map[int64]int64{}
		for _, row := range rows {
			found, err := models.Exists[models.ScheduledVolumeBackup](w.Ctx, "backupable_type=$1 AND backupable_id=$2", volumeClass, row.ID)
			if err != nil {
				return nil, err
			}
			if !found {
				scheduled[row.ID] = 1
			}
		}
		slices.SortStableFunc(rows, func(a, b *models.LocalPersistentVolume) int {
			if by := scheduled[a.ID] - scheduled[b.ID]; by != 0 {
				return int(by)
			}
			return int(a.ID - b.ID)
		})
	}
	return all, nil
}

// pruneStorageBackups removes the schedules that the file no longer has. It runs before the storages are written, because
// a volume with a schedule cannot be deleted.
func (w *writer) pruneStorageBackups(owner *apiwrite.Record, desired any) error {
	volumes, err := w.backupVolumes(owner)
	if err != nil {
		return err
	}
	for _, key := range volumes.keys {
		if !has(desired, key) {
			if err := w.deleteSchedules(volumes.rows[key]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *writer) deleteSchedules(volumes []*models.LocalPersistentVolume) error {
	for _, volume := range volumes {
		backups, err := models.List[models.ScheduledVolumeBackup](w.Ctx, "id", "backupable_type=$1 AND backupable_id=$2", volumeClass, volume.ID)
		if err != nil {
			return err
		}
		for _, backup := range backups {
			if err := storagespkg.DeleteSchedule(w.Unit, backup); err != nil {
				return err
			}
		}
	}
	return nil
}

// storageBackups runs after the volumes exist. A volume that only a deployment creates gets its schedule at a later apply.
func (w *writer) storageBackups(owner *apiwrite.Record, desired any) error {
	if err := w.pruneStorageBackups(owner, desired); err != nil {
		return err
	}
	volumes, err := w.backupVolumes(owner)
	if err != nil {
		return err
	}
	for _, e := range entries(desired) {
		rows := volumes.rows[e.key]
		if len(rows) == 0 {
			continue
		}
		storages := []int64{}
		for _, name := range texts(cast(get(e.value, "s3_storage"))) {
			storage, _, err := w.credential("s3_storage", name)
			if err != nil {
				return err
			}
			if storage == nil {
				return fmt.Errorf(`S3 storage "%s" not found.`, name)
			}
			if !slices.Contains(storages, storage.ID()) {
				storages = append(storages, storage.ID())
			}
		}
		attributes := apiwrite.M("team_id", w.Link.Team, "s3_storage_id", nil)
		remotely := truthy(get(e.value, "save_s3"))
		if !remotely {
			storages = []int64{}
		} else if len(storages) > 0 {
			attributes.Set("s3_storage_id", storages[0])
		}
		for _, o := range volumeBackup {
			attributes.Set(o.column, or(get(e.value, o.key), o.standard))
		}
		attributes.Set("disable_local_backup", remotely && truthy(attributes.Get("disable_local_backup")))
		backup, err := models.First[models.ScheduledVolumeBackup](w.Ctx, "id", "backupable_type=$1 AND backupable_id=$2", volumeClass, rows[0].ID)
		if err != nil {
			return err
		}
		if backup, err = upsert(w, backup, apiwrite.M("backupable_type", volumeClass, "backupable_id", rows[0].ID), attributes); err != nil {
			return err
		}
		destinations := backupschedules.Destinations{Kind: "scheduled_volume_backup", ID: backup.ID}
		stored, err := destinations.Stored(w.Unit)
		if err != nil {
			return err
		}
		if err := destinations.Replace(w.Unit, stored, storages); err != nil {
			return err
		}
		if err := w.deleteSchedules(rows[1:]); err != nil {
			return err
		}
	}
	return nil
}

// generate makes the value of a variable. length is nil for a UUID.
func generate(kind string, length any) string {
	switch kind {
	case "uuid":
		return phpvalue.UUID()
	case "base64":
		size := int(apiwrite.Int(length))
		random := make([]byte, (size*3+3)/4+3)
		rand.Read(random)
		return base64.StdEncoding.EncodeToString(random)[:size]
	}
	return str.Random(int(apiwrite.Int(or(length, int64(64)))))
}
