package composestore

import (
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/envvars"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/sqltext"
)

// Workdir is $service->workdir().
func Workdir(uuid string) string { return "/data/coolify/services/" + uuid }

// Save writes what the last parser call changed.
func (s *Service) Save() error {
	directory := Workdir(s.Record.UUID())
	storageOwner := map[any]*compose.Part{}
	for _, part := range s.State.Parts {
		for _, volume := range part.Volumes {
			storageOwner[volume] = part
		}
		for _, file := range part.Files {
			storageOwner[file] = part
		}
	}
	err := s.replay(s.State.Changes, directory, func(row any) *apiwrite.Record { return s.rows[storageOwner[row]] })
	if err != nil {
		return err
	}
	if err := s.saveParts(); err != nil {
		return err
	}
	for _, part := range s.State.Parts {
		if err := s.saveStorages(s.rows[part], &part.Storages); err != nil {
			return err
		}
	}
	for _, moved := range s.State.MovedDomains {
		class := s.rows[moved.From].Model.Class
		if _, err := s.unit.Tx.ExecContext(s.unit.Ctx, "UPDATE managed_dns_record_references SET resource_id=$1,updated_at=$2 WHERE resource_type=$3 AND resource_id=$4",
			s.rows[moved.To].ID(), s.unit.Now(), class, s.rows[moved.From].ID()); err != nil {
			return err
		}
	}
	s.State.Changes, s.State.MovedDomains = nil, nil
	return s.forget(s.State.Compose)
}

func (s *Service) saveParts() error {
	for _, part := range s.State.Parts {
		if err := s.update(part); err != nil {
			return err
		}
	}
	return nil
}

// Save writes what the last parser call changed.
func (a *Application) Save() error {
	err := a.replay(a.State.Changes, "/data/coolify/applications/"+a.Record.UUID(), func(any) *apiwrite.Record { return a.Record })
	if err != nil {
		return err
	}
	if err := a.saveStorages(a.Record, &a.State.Storages); err != nil {
		return err
	}
	for _, preview := range a.State.Previews {
		if err := a.update(preview); err != nil {
			return err
		}
	}
	for _, database := range a.State.Databases {
		if err := a.update(database); err != nil {
			return err
		}
		if !database.DisableBackups {
			continue
		}
		database.DisableBackups = false
		row := a.rows[database]
		if _, err := a.unit.Tx.ExecContext(a.unit.Ctx, "UPDATE scheduled_database_backups SET enabled=false,updated_at=$1 WHERE database_type=$2 AND database_id=$3",
			a.unit.Now(), row.Model.Class, row.ID()); err != nil {
			return err
		}
	}
	a.State.Changes = nil
	return a.forget(a.State.Compose)
}

// replay repeats the writes of the parser that have an audit event or make a
// new row. owner finds the resource of a new volume or file.
func (s *store) replay(changes []compose.Change, directory string, owner func(any) *apiwrite.Record) error {
	for _, change := range changes {
		if change.Kind == compose.FilesRead {
			resource := s.owner.Record
			if part, ok := change.Row.(*compose.Part); ok {
				resource = s.rows[part]
			}
			s.unit.Dispatch(handoff.Job{Class: `App\Jobs\ServerFilesFromServerJob`, Args: handoff.Args{
				"resource": resource.Ref()}})
			continue
		}
		var err error
		switch row := change.Row.(type) {
		case compose.Columns:
			for _, changed := range row {
				set(s.owner.Record, changed.Name, changed.Value)
			}
			err = s.unit.SaveWithoutHooks(s.owner.Record)
		case *compose.Variable:
			save := func() error { return s.saveVariable(change, row) }
			if change.Kind == compose.Created {
				err = s.unit.AsSavepoint(save)
			} else {
				err = save()
			}
		case *compose.Part:
			kind := "service_application"
			if row.IsDatabase {
				kind = "service_database"
			}
			err = s.create(row, kind, "uuid", row.UUID, "service_id", s.owner.ID())
		case *compose.Database:
			err = s.create(row, "service_database", "name", row.Name, "application_id", s.owner.ID())
		case *compose.Volume:
			err = s.createStorage(row, "local_persistent_volume", owner(row))
		case *compose.File:
			if err = s.createStorage(row, "local_file_volume", owner(row)); err == nil && !row.Pending && !row.IsHostFile && isInside(row.FsPath, directory) {
				s.unit.Dispatch(handoff.Job{Class: `App\Jobs\ServerStorageSaveJob`, Args: handoff.Args{"localFileVolume": handoff.Model("LocalFileVolume", s.rows[row].ID())}})
			}
		default:
			err = fmt.Errorf("composestore: no write for %T", row)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *store) create(row any, kind string, columns ...any) error {
	s.rows[row] = s.unit.New(kind)
	set(s.rows[row], columns...)
	return s.update(row)
}

func (s *store) createStorage(row any, kind string, owner *apiwrite.Record) error {
	if owner == nil {
		return nil // The parser removed the new storage again.
	}
	s.owners[row] = owner
	return s.create(row, kind, "resource_type", owner.Model.Class, "resource_id", owner.ID())
}

// update writes the state of one row. It writes nothing for an equal row.
func (s *store) update(row any) error {
	rec, touched := s.rows[row], false
	switch v := row.(type) {
	case *compose.Part:
		touched = v.Touched
		set(rec, "name", v.Name, "human_name", v.HumanName, "image", v.Image, "is_migrated", v.IsMigrated, "is_removed_from_compose", v.IsRemoved,
			"exclude_from_status", v.ExcludeFromStatus, "is_log_drain_enabled", v.LogDrain, "ports", v.Ports,
			"is_gzip_enabled", v.Gzip, "is_stripprefix_enabled", v.StripPrefix)
		if !v.IsDatabase {
			set(rec, "fqdn", v.FQDN, "domain_port_overrides", v.DomainPortOverrides, "domain_endpoints", v.DomainEndpoints,
				"noindex_domains", v.NoindexDomains, "domain_dns_statuses", v.DomainDNSStatuses, "is_domain_removed", v.IsDomainRemoved,
				"redirect", v.Redirect, "is_force_https_enabled", v.ForceHTTPS, "is_permanent_redirect_enabled", v.PermanentRedirect,
				"traefik_certificate_resolver", v.CertificateResolver)
		}
	case *compose.Database:
		set(rec, "image", v.Image, "custom_type", v.CustomType, "is_removed_from_compose", v.IsRemoved)
	case *compose.Preview:
		set(rec, "fqdn", v.FQDN, "domain_port_overrides", v.DomainPortOverrides, "docker_compose_domains", v.ComposeDomains)
	case *compose.Volume:
		set(rec, "name", v.Name, "mount_path", v.MountPath, "host_path", v.HostPath, "is_external", v.IsExternal,
			"is_preview_suffix_enabled", v.PreviewSuffix, "ignores_compose_driver_options", v.IgnoreDriverOptions)
	case *compose.File:
		touched = v.Touched
		set(rec, "fs_path", v.FsPath, "fs_path_hash", phpvalue.SHA256(v.FsPath), "mount_path", v.MountPath, "variable_fs_path", v.VariableFsPath,
			"is_directory", v.IsDirectory, "is_host_file", v.IsHostFile, "is_preview_suffix_enabled", v.PreviewSuffix,
			"compose_status", v.ComposeStatus, "pending_initialization", v.Pending)
		if stored := text(rec, "content"); (stored == nil) != (v.Content == nil) || v.Content != nil && *stored != *v.Content {
			set(rec, "content", s.encrypted(v.Content))
		}
	}
	if touched && rec.Exists {
		rec.SetRaw("updated_at", s.unit.Now().Format("2006-01-02 15:04:05"))
	}
	return s.unit.SaveWithoutHooks(rec)
}

// saveStorages updates the storages of one resource and deletes the rows that the parser dropped.
func (s *store) saveStorages(owner *apiwrite.Record, storages *compose.Storages) error {
	for _, volume := range storages.Volumes {
		if err := s.update(volume); err != nil {
			return err
		}
	}
	for _, file := range storages.Files {
		if err := s.update(file); err != nil {
			return err
		}
	}
	for row, resource := range s.owners {
		file, ok := row.(*compose.File)
		if !ok || resource != owner || slices.Contains(storages.Files, file) {
			continue
		}
		if err := s.unit.DeleteWithoutEvents(s.rows[row]); err != nil {
			return err
		}
		delete(s.rows, row)
		delete(s.owners, row)
	}
	return nil
}

func (s *store) saveVariable(change compose.Change, row *compose.Variable) error {
	kind, v := change.Kind, change.Variable
	rec := s.rows[row]
	if kind == compose.Deleted {
		delete(s.rows, row)
		return s.unit.DeleteWithoutEvents(rec)
	}
	created := rec == nil
	var stored *string
	if created {
		rec = s.unit.New("environment_variable")
		s.rows[row] = rec
		if _, err := s.unit.Tx.ExecContext(s.unit.Ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", lockKey(s.owner.Record, v)); err != nil {
			return err
		}
		set(rec, "key", v.Key, "resourceable_type", s.owner.Model.Class, "resourceable_id", s.owner.ID(), "is_preview", v.IsPreview)
	} else {
		var err error
		if stored, err = envvars.RecordValue(s.unit, rec); err != nil {
			return err
		}
	}
	if v.Value != nil && strings.Contains(*v.Value, "{{") {
		before := ""
		if stored != nil {
			before = *stored
		}
		if err := s.owner.AuthorizeReferences(before, *v.Value, "value", envvars.AllowWithoutUser); err != nil {
			return err
		}
	}
	if (created || change.WritesValue) && v.Value != nil || (stored == nil) != (v.Value == nil) || v.Value != nil && *stored != *v.Value {
		set(rec, "value", s.serialized(v.Value))
	}
	set(rec, "comment", v.Comment, "is_required", v.IsRequired, "is_shared", v.IsShared, "is_shown_once", v.IsShownOnce, "is_literal", v.IsLiteral,
		"is_multiline", v.IsMultiline, "is_runtime", v.IsRuntime, "is_buildtime", v.IsBuildtime, "is_production_value_copy", v.IsProductionCopy,
		"preserve_compose_null", v.PreserveNull, "compose_services", v.Services)
	if created {
		version, err := release()
		if err != nil {
			return err
		}
		set(rec, "version", version)
	}
	if kind == compose.CreatedPreviewCopy {
		return s.unit.SaveQuietly(rec)
	}
	return s.unit.SaveWithoutHooks(rec)
}

// forget is forgetGeneratedComposeOfResource(): a query without events that
// clears the generated file, which holds the old value of a locked variable.
func (s *store) forget(generated *string) error {
	if generated != nil || s.owner.Raw("docker_compose") == nil {
		return nil
	}
	table := sqltext.Name(s.owner.Model.Table)
	_, err := s.unit.Tx.ExecContext(s.unit.Ctx, "UPDATE "+table+" SET docker_compose=NULL,updated_at=$1 WHERE id=$2", s.unit.Now(), s.owner.ID())
	return err
}

// lockKey is the lock that EnvironmentVariable takes before an insert, because
// the table has no unique index.
func lockKey(owner *apiwrite.Record, v compose.Variable) string {
	preview := 0
	if v.IsPreview {
		preview = 1
	}
	return fmt.Sprintf("environment_variables:%s:%d:%d:%s", owner.Model.Class, owner.ID(), preview, v.Key)
}
