package backups

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/compose/php"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/internal/stopping"
	"app/internal/storages"
	"app/models"
)

const defaultVolumeTimeout = 36000

// volumeSchedule is a ScheduledVolumeBackup.
type volumeSchedule struct {
	*live.Deps
	id, targetID                                   int64
	uuid, targetClass                              string
	team                                           sql.NullInt64
	enabled, saveS3, disableLocal, stopsContainers bool
	timeout                                        int64 // Seconds.
	local, remote                                  limits
}

type volumeArguments struct {
	Backup        handoff.ModelRef
	ExecutionUUID *string `json:"executionUuid"`
	occurrence
}

func volumeArgs(raw json.RawMessage) (args volumeArguments, err error) {
	return args, json.Unmarshal(raw, &args)
}

func loadVolumeSchedule(ctx context.Context, d *live.Deps, id int64) (*volumeSchedule, error) {
	b := &volumeSchedule{Deps: d, id: id}
	err := d.DB.QueryRowContext(ctx, `SELECT uuid, team_id, enabled, save_s3, disable_local_backup, stop_during_backup, COALESCE(timeout, $2::bigint), backupable_type, backupable_id,
			retention_amount_locally, retention_days_locally, retention_max_storage_locally::float8, retention_amount_s3, retention_days_s3, retention_max_storage_s3::float8
		FROM scheduled_volume_backups WHERE id = $1`, id, defaultVolumeTimeout).
		Scan(&b.uuid, &b.team, &b.enabled, &b.saveS3, &b.disableLocal, &b.stopsContainers, &b.timeout, &b.targetClass, &b.targetID,
			&b.local.amount, &b.local.days, &b.local.gigabytes, &b.remote.amount, &b.remote.days, &b.remote.gigabytes)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, live.ErrMissingModel
	}
	return b, err
}

// volumeTarget is the volume or directory of a schedule.
type volumeTarget struct {
	*apiwrite.Record
	directory  bool // A LocalFileVolume, else a LocalPersistentVolume.
	model      string
	resourceID int64
	place      *place // The page of the resource: the service for a part of it. Nil when it is gone.
}

// target returns nil when the storage is gone.
func (b *volumeSchedule) target(ctx context.Context) (*volumeTarget, error) {
	kind := map[string]string{`App\Models\LocalPersistentVolume`: "local_persistent_volume", `App\Models\LocalFileVolume`: "local_file_volume"}[b.targetClass]
	if kind == "" {
		return nil, nil
	}
	t := &volumeTarget{directory: kind == "local_file_volume"}
	err := b.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		t.Record, err = u.Load(kind, "id = $1", b.targetID)
		return err
	})
	if err != nil || t.Record == nil {
		return nil, err
	}
	t.model, t.resourceID = strings.TrimPrefix(t.Text("resource_type"), `App\Models\`), apiwrite.Int(t.Raw("resource_id"))
	class, table, id := t.model, stopping.Tables[t.model], t.resourceID
	if part := map[string]sqltext.SQL{"ServiceApplication": "service_applications", "ServiceDatabase": "service_databases"}[t.model]; part != "" {
		var service sql.NullInt64
		if err := b.DB.QueryRowContext(ctx, `SELECT service_id FROM `+part+` WHERE id = $1 AND deleted_at IS NULL`, id).Scan(&service); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		class, table, id = "Service", "services", service.Int64
	} else if class == "Application" {
		table = "applications"
	}
	if table != "" {
		t.place, err = loadPlace(ctx, b.DB, class, sqltext.Name(table), id)
	}
	return t, err
}

func (t *volumeTarget) kind() string {
	if t.directory {
		return "Directory"
	}
	return "Volume"
}

func (t *volumeTarget) name() string {
	if t.directory {
		return t.Text("fs_path")
	}
	return t.Text("name")
}

// label is the name of the target in file names.
func (t *volumeTarget) label() string {
	return strings.ToLower(t.kind()) + "-" + php.Slug(t.name())
}

// isDockerVolume reports a volume that Docker manages.
func (t *volumeTarget) isDockerVolume() bool {
	return !t.directory && !phpvalue.Filled(t.Text("host_path"))
}

// source is sourcePath(): the volume or the path on the server.
var unresolvedBind = regexp.MustCompile(`^\$(?:\{\w+\}|\w+)(?:/[^$]*)?$`)

func (t *volumeTarget) source(ctx context.Context, d *live.Deps, server *remote.Server) (path string, err error) {
	if !t.directory {
		if t.isDockerVolume() {
			return t.Text("name"), nil
		}
		return t.Text("host_path"), nil
	}
	if !apiwrite.Bool(t.Raw("is_directory")) {
		return "", errors.New("The backup target is not a directory or persistent volume.")
	}
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		volume, err := models.Of[models.LocalFileVolume](t.Record)
		if err != nil {
			return err
		}
		file, err := storages.Of(u, volume)
		if err != nil {
			return err
		}
		path = volume.FsPath
		if unresolvedBind.MatchString(path) {
			return errors.New("Coolify cannot resolve the host path " + path + " of this directory. Set its variable to an absolute path and redeploy the resource.")
		}
		if file != nil && file.UsesBindSource() {
			path, err = file.BindPath(ctx, server)
			return err
		}
		if !strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "~") {
			if file == nil {
				return errors.New("The directory backup workdir is unavailable.")
			}
			path = strings.TrimRight(storages.Workdir(file.Owner), "/") + "/" + strings.TrimLeft(strings.TrimPrefix(path, "."), "/")
		}
		return nil
	})
	return path, err
}

// link is resourceUrl(). It is nil when a parent of the resource is gone.
func (t *volumeTarget) link(ctx context.Context, d *live.Deps) (*string, error) {
	link := t.place.link()
	if link == "" {
		return nil, nil
	}
	base, err := baseURL(ctx, d)
	if err != nil {
		return nil, err
	}
	address, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	link = strings.TrimRight(base, "/") + address.Path
	return &link, nil
}

// redact hides the keys of the storages.
func (b *volumeSchedule) redact(ctx context.Context, text string) string {
	secrets, ok := storageSecrets(ctx, b.Deps, backupstorage.Volume, b.id)
	if !ok {
		return redactionFailed
	}
	return redactLocked(text, secrets)
}
