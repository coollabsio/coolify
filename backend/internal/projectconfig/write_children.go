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
	"app/internal/databaseops"
	"app/internal/export"
	"app/internal/handoff"
	"app/internal/remote"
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
type rowsByName struct {
	names []string
	rows  map[string]*apiwrite.Record
}

func byName(rows []*apiwrite.Record, name func(*apiwrite.Record) string) *rowsByName {
	all := &rowsByName{rows: map[string]*apiwrite.Record{}}
	for _, row := range rows {
		key := name(row)
		if all.rows[key] == nil {
			all.names = append(all.names, key)
		}
		all.rows[key] = row
	}
	return all
}

func (r *rowsByName) take(name string) *apiwrite.Record {
	row := r.rows[name]
	delete(r.rows, name)
	return row
}

func (r *rowsByName) rest() []*apiwrite.Record {
	var rows []*apiwrite.Record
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

func (w *writer) owned(kind, prefix string, owner *apiwrite.Record, more string) ([]*apiwrite.Record, error) {
	return w.List(kind, "id", prefix+"_type=$1 AND "+prefix+"_id=$2"+more, owner.Model.Class, owner.ID())
}

func (w *writer) newOwned(kind, prefix string, owner *apiwrite.Record) (*apiwrite.Record, error) {
	row := w.New(kind)
	return row, row.Fill(apiwrite.M(prefix+"_type", owner.Model.Class, prefix+"_id", owner.ID()))
}

// store saves a new row or a changed one.
func (w *writer) store(row *apiwrite.Record, attributes *apiwrite.Map) error {
	if err := row.Fill(attributes); err != nil {
		return err
	}
	return w.Save(row)
}

func (w *writer) deleteAll(rows []*apiwrite.Record) error {
	for _, row := range rows {
		if err := w.Delete(row); err != nil {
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
	rows, err := w.owned("local_persistent_volume", "resource", owner, "")
	if err != nil {
		return err
	}
	existing := byName(rows, func(row *apiwrite.Record) string { return export.VolumeKey(owner.UUID(), row.Text("name")) })
	for _, e := range entries(desired) {
		volume := existing.take(e.key)
		var name any = owner.UUID() + "-" + e.key
		if volume != nil {
			name = volume.Raw("name")
		} else if volume, err = w.newOwned("local_persistent_volume", "resource", owner); err != nil {
			return err
		}
		if err := w.store(volume, apiwrite.M("name", or(get(e.value, "volume_name"), name), "mount_path", get(e.value, "mount"), "host_path", get(e.value, "host_path"),
			"is_preview_suffix_enabled", or(get(e.value, "preview_suffix"), true), "is_external", or(get(e.value, "external"), false))); err != nil {
			return err
		}
	}
	standard := export.Volumes(strings.TrimPrefix(owner.Model.Type, "standalone_"))
	return w.deleteAll(slices.DeleteFunc(existing.rest(), func(row *apiwrite.Record) bool {
		return slices.Contains(standard, export.VolumeKey(owner.UUID(), row.Text("name")))
	}))
}

func (w *writer) files(owner *apiwrite.Record, desired any) error {
	rows, err := w.owned("local_file_volume", "resource", owner, " AND NOT is_based_on_git")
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
			if file, err = w.newOwned("local_file_volume", "resource", owner); err != nil {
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
			storagespkg.Write(w.Unit, file)
		}
	}
	return w.deleteAll(existing.rest())
}

func (w *writer) tasks(owner *apiwrite.Record, desired any) error {
	column := owner.Model.Type + "_id"
	rows, err := w.List("scheduled_task", "id", column+"=$1", owner.ID())
	if err != nil {
		return err
	}
	existing := byName(rows, func(row *apiwrite.Record) string { return row.Text("name") })
	for _, e := range entries(desired) {
		task := existing.take(e.key)
		if task == nil {
			task = w.New("scheduled_task")
			if err := task.Set("name", e.key); err != nil {
				return err
			}
		}
		if err := w.store(task, apiwrite.M(column, owner.ID(), "team_id", w.Link.Team, "command", get(e.value, "command"), "frequency", get(e.value, "frequency"),
			"container", get(e.value, "container"), "timeout", or(get(e.value, "timeout"), int64(300)), "enabled", or(get(e.value, "enabled"), true),
			"use_shell", or(get(e.value, "use_shell"), true))); err != nil {
			return err
		}
	}
	return w.deleteAll(existing.rest())
}

// backups writes the database backups. The file has no names for them, so the position selects the row.
func (w *writer) backups(owner *apiwrite.Record, desired any) error {
	rows, err := w.owned("scheduled_database_backup", "database", owner, "")
	if err != nil {
		return err
	}
	list := entries(desired)
	for i, e := range list {
		attributes := apiwrite.M("team_id", w.Link.Team, "s3_storage_id", nil)
		if name := get(e.value, "s3_storage"); name != nil {
			storage, _, err := w.credential("s3_storage", text(name))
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
		var backup *apiwrite.Record
		if i < len(rows) {
			backup = rows[i]
		} else if backup, err = w.newOwned("scheduled_database_backup", "database", owner); err != nil {
			return err
		}
		if err := w.store(backup, attributes); err != nil {
			return err
		}
	}
	return w.deleteAll(rows[min(len(list), len(rows)):])
}

func (w *writer) tags(owner *apiwrite.Record, desired any) error {
	ids := []int64{}
	for _, name := range texts(cast(desired)) {
		tag, err := models.First[models.Tag](w.Ctx, "id", "team_id=$1 AND name=$2", w.Link.Team, name)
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
	names := []string{}
	for _, s := range sources {
		names = append(names, s.name)
	}
	if _, err := w.Tx.ExecContext(w.Ctx, "DELETE FROM secret_manager_links WHERE resourceable_type=$1 AND resourceable_id=$2 AND NOT name=ANY($3)", owner.Model.Class, owner.ID(), names); err != nil {
		return err
	}
	links, err := w.owned("secret_manager_link", "resourceable", owner, "")
	if err != nil {
		return err
	}
	existing := byName(links, func(row *apiwrite.Record) string { return row.Text("name") })
	for _, s := range sources {
		token, _, err := w.credential("integration_token", s.token)
		if err != nil {
			return err
		}
		if token == nil {
			return fmt.Errorf(`Integration token "%s" not found.`, s.token)
		}
		link := existing.take(s.name)
		if link == nil {
			if link, err = w.newOwned("secret_manager_link", "resourceable", owner); err != nil {
				return err
			}
			if err := link.Set("name", s.name); err != nil {
				return err
			}
		}
		settings := apiwrite.M()
		for _, e := range s.settings {
			if filled(e.value) {
				settings.Set(e.key, e.value)
			}
		}
		attributes := apiwrite.M("integration_token_id", token.ID(), "settings", nil)
		if settings.Len() > 0 {
			attributes.Set("settings", settings)
		}
		if err := w.store(link, attributes); err != nil {
			return err
		}
	}
	return nil
}

// additionalServers also stops the containers on the servers that no longer run the application. main is the server of
// the application.
func (w *writer) additionalServers(app *apiwrite.Record, main int64, desired any) error {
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
			return fmt.Errorf(`Server "%s" not found.`, text(name))
		}
		where, args := "server_id=$1", []any{servers[0].ID()}
		if named := get(e.value, "destination"); named != nil {
			where, args = where+" AND network=$2", append(args, text(named))
		}
		found, err := models.List[models.StandaloneDocker](w.Ctx, "id", where, args...)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return fmt.Errorf(`No destination for server "%s".`, text(name))
		}
		wanted = append(wanted, network{found[0].ID, servers[0].ID()})
	}
	rows, err := w.Tx.QueryContext(w.Ctx, "SELECT a.standalone_docker_id, a.server_id FROM additional_destinations a JOIN standalone_dockers d ON d.id=a.standalone_docker_id WHERE a.application_id=$1 ORDER BY a.id", app.ID())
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
	if _, err := w.Tx.ExecContext(w.Ctx, "DELETE FROM additional_destinations WHERE application_id=$1 AND NOT standalone_docker_id=ANY($2)", app.ID(), ids); err != nil {
		return err
	}
	for i, n := range wanted {
		if slices.Contains(ids[:i], n.id) {
			continue
		}
		statement := "INSERT INTO additional_destinations(application_id, standalone_docker_id, server_id) VALUES($1,$2,$3)"
		if slices.ContainsFunc(before, func(old network) bool { return old.id == n.id }) {
			statement = "UPDATE additional_destinations SET server_id=$3 WHERE application_id=$1 AND standalone_docker_id=$2"
		}
		if _, err := w.Tx.ExecContext(w.Ctx, statement, app.ID(), n.id, n.server); err != nil {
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
		if s := server.Settings; s.Reachable && s.Usable && !s.ForceDisabled && !server.HasPlaceholderIP() {
			w.Dispatch(handoff.Job{Class: `App\Actions\Application\StopApplicationOneServer`, Args: handoff.Args{
				"application": handoff.Model("Application", app.ID()), "server": handoff.Model("Server", n.server),
			}})
		}
	}
	return nil
}

// backupVolumes are the volumes that can have a schedule, by their key in the file. The first row of a key has the schedule.
type backupVolumes struct {
	keys []string
	rows map[string][]*apiwrite.Record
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
	all := &backupVolumes{rows: map[string][]*apiwrite.Record{}}
	for _, one := range owners {
		volumes, err := w.owned("local_persistent_volume", "resource", one, "")
		if err != nil {
			return nil, err
		}
		for _, volume := range volumes {
			key := export.VolumeKey(owner.UUID(), volume.Text("name"))
			if all.rows[key] == nil {
				all.keys = append(all.keys, key)
			}
			all.rows[key] = append(all.rows[key], volume)
		}
	}
	for _, rows := range all.rows {
		scheduled := map[int64]int64{}
		for _, row := range rows {
			found, err := models.Exists[models.ScheduledVolumeBackup](w.Ctx, "backupable_type=$1 AND backupable_id=$2", row.Model.Class, row.ID())
			if err != nil {
				return nil, err
			}
			if !found {
				scheduled[row.ID()] = 1
			}
		}
		slices.SortStableFunc(rows, func(a, b *apiwrite.Record) int {
			if by := scheduled[a.ID()] - scheduled[b.ID()]; by != 0 {
				return int(by)
			}
			return int(a.ID() - b.ID())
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

func (w *writer) deleteSchedules(volumes []*apiwrite.Record) error {
	for _, volume := range volumes {
		backups, err := w.owned("scheduled_volume_backup", "backupable", volume, "")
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
		backups, err := w.owned("scheduled_volume_backup", "backupable", rows[0], "")
		if err != nil {
			return err
		}
		if len(backups) == 0 {
			backup, err := w.newOwned("scheduled_volume_backup", "backupable", rows[0])
			if err != nil {
				return err
			}
			backups = append(backups, backup)
		}
		if err := w.store(backups[0], attributes); err != nil {
			return err
		}
		destinations := backupschedules.Destinations{Kind: "scheduled_volume_backup", ID: backups[0].ID()}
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
		return databaseops.UUID()
	case "base64":
		size := int(apiwrite.Int(length))
		random := make([]byte, (size*3+3)/4+3)
		rand.Read(random)
		return base64.StdEncoding.EncodeToString(random)[:size]
	}
	return str.Random(int(apiwrite.Int(or(length, int64(64)))))
}
