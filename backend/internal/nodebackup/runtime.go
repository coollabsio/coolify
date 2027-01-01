package nodebackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/clusternode"
	"app/internal/envvars"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"go.laravel.com/str"
)

const (
	// TeamCredentialsMessage is the denial of useTeamCredentials.
	TeamCredentialsMessage = "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages."
	// StorageMessage is the error of a storage that is not of the team of the workload.
	StorageMessage = "The S3 storage of this backup does not exist or belongs to another team. Select an S3 storage of the team."
	// DumpUnavailableMessage is the error of a database engine without dump backups.
	DumpUnavailableMessage = "Dump backups are not available for this database."
	// NoDatabaseServerMessage is the error of a database without a Node.
	NoDatabaseServerMessage = "The database has no server. Deploy it first."
	// NoVolumeDataMessage is the error of a volume without a Node.
	NoVolumeDataMessage = "The volume has no data yet. Deploy the application first."
	// MovingMessage is the error of a backup of a moving volume.
	MovingMessage = "The volume is moving to another server. The backup runs again at its next schedule after the move."
	// SharedStopMessage is BackupNodeVolume::SHARED_STOP_ERROR.
	SharedStopMessage = "This volume is shared by several services of the stack, so the backup cannot stop a container. Turn off Stop during backup: the backup then reads the files while the services run, so files that change during the backup can be inconsistent."
	// All is the database name of an execution that dumped every database.
	All = "all"
	// RedactionFailed is the result when the secrets cannot be read.
	RedactionFailed = "[LOG SUPPRESSED: REDACTION FAILED]"
)

var databaseNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)

// NodeWorkloadClass is the morph class of a NodeWorkload.
func NodeWorkloadClass() string { return apiwrite.ModelOf("node_workload").Class }

// NodeVolumeClass is the morph class of a NodeVolume.
func NodeVolumeClass() string { return apiwrite.ModelOf("node_volume").Class }

// DataNode is DumpNodeDatabase::dataNode(): the Node of the data volume, else the first Node of the database.
func DataNode(ctx context.Context, workloadID int64) (*models.Node, error) {
	ids, err := models.Select[int64](ctx, `SELECT node_id FROM node_volumes WHERE node_workload_id=$1 AND node_id IS NOT NULL ORDER BY id LIMIT 1`, workloadID)
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 && ids[0] != nil && *ids[0] != 0 {
		found, err := models.Select[models.Node](ctx, `SELECT n.* FROM nodes n JOIN node_workload_nodes p ON p.node_id=n.id
 WHERE p.node_workload_id=$1 AND n.id=$2 ORDER BY n.id LIMIT 1`, workloadID, *ids[0])
		if err != nil || len(found) == 0 {
			return nil, err
		}
		return found[0], nil
	}
	return FirstNode(ctx, workloadID)
}

// FirstNode is the first Node of a workload by Node ID.
func FirstNode(ctx context.Context, workloadID int64) (*models.Node, error) {
	found, err := models.Select[models.Node](ctx, `SELECT n.* FROM nodes n JOIN node_workload_nodes p ON p.node_id=n.id
 WHERE p.node_workload_id=$1 ORDER BY n.id LIMIT 1`, workloadID)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return found[0], nil
}

// EnsureCapabilities gives the refusal of a Node that does not report one of the commands.
func EnsureCapabilities(node *models.Node, capabilities []string) error {
	for _, capability := range capabilities {
		if supported, _ := clusternode.Supports(node, capability); !supported {
			return &workload.Refusal{Message: fmt.Sprintf("Server %s does not support %s. Upgrade Sentinel and try again.", node.Name, capability)}
		}
	}
	return nil
}

// NodeOf turns an optional Node into the refusal of a missing one.
func NodeOf(node *models.Node, message string) (*models.Node, error) {
	if node == nil {
		return nil, &workload.Refusal{Message: message}
	}
	return node, nil
}

// DumpWorkload is DumpNodeDatabase::workload(): the database workload of a schedule.
func DumpWorkload(ctx context.Context, backup *models.ScheduledDatabaseBackup) (*models.NodeWorkload, error) {
	return DumpWorkloadOf(ctx, backup.DatabaseType, backup.DatabaseID)
}

// DumpWorkloadOf is DumpWorkload for the database type and ID of a schedule.
func DumpWorkloadOf(ctx context.Context, databaseType string, databaseID int64) (*models.NodeWorkload, error) {
	if databaseType != NodeWorkloadClass() {
		return nil, &workload.Refusal{Message: DumpUnavailableMessage}
	}
	found, err := models.First[models.NodeWorkload](ctx, "", "id=$1", databaseID)
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, &workload.Refusal{Message: DumpUnavailableMessage}
	}
	engine := workload.Engine(found)
	if engine == nil || !engine.Dumps {
		return nil, &workload.Refusal{Message: DumpUnavailableMessage}
	}
	return found, nil
}

// DatabaseNames is nodeDatabasesToBackup(): the databases that a scheduled run dumps.
func DatabaseNames(u *apiwrite.Unit, w *models.NodeWorkload, dumpAll bool, configured string) ([]string, error) {
	engine := workload.Engine(w)
	if engine == nil || !engine.Dumps {
		return nil, &workload.Refusal{Message: DumpUnavailableMessage}
	}
	if dumpAll || engine.DatabaseKey == "" {
		return []string{All}, nil
	}
	var names []string
	for _, part := range strings.Split(configured, ",") {
		if name := strings.TrimSpace(part); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		value, err := DatabaseCredential(u, w, engine.DatabaseKey)
		if err != nil {
			return nil, err
		}
		if value != nil && *value != "" && *value != "0" {
			names = append(names, *value)
		}
	}
	if len(names) == 0 {
		return []string{All}, nil
	}
	seen := map[string]bool{}
	var out []string
	for _, name := range names {
		if !databaseNamePattern.MatchString(name) {
			return nil, fmt.Errorf("The database name %q is invalid. Use letters, digits, `_`, and `-`.", name)
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out, nil
}

// DatabaseCredential is the value of the database credential variable of a database, or nil.
func DatabaseCredential(u *apiwrite.Unit, w *models.NodeWorkload, key string) (*string, error) {
	owner, err := workload.Variables(u, w)
	if err != nil {
		return nil, err
	}
	variable, err := owner.Find(key, false)
	if err != nil || variable == nil {
		return nil, err
	}
	value, err := envvars.Value(u, variable)
	if err != nil {
		return nil, err
	}
	if value != nil && *value == "" {
		return nil, nil
	}
	return value, nil
}

// DumpKey is DumpNodeDatabase::key().
func DumpKey(team int64, w *models.NodeWorkload, engine string, database string, now time.Time) string {
	extension := "rdb"
	switch engine {
	case "postgresql":
		extension = "dump"
		if database == All {
			extension = "sql"
		}
	case "mysql", "mariadb":
		extension = "sql"
	case "mongodb":
		extension = "archive"
	}
	return fmt.Sprintf("database-backups/%d/%s/%s-%s.%s.zst", team, w.UUID, str.Slug(database), now.UTC().Format("20060102-150405"), extension)
}

// VolumeKey is the S3 key of a volume backup.
func VolumeKey(team int64, owner string, volume *models.NodeVolume, now time.Time) string {
	return fmt.Sprintf("volume-backups/%d/%s/%s/%s-%s.tar.zst", team, owner, volume.UUID, str.Slug(volume.Name), now.UTC().Format("20060102-150405"))
}

// PodmanName is NodeVolume::podmanName().
func PodmanName(volume *models.NodeVolume) string { return "coolify-vol-" + volume.UUID }

// ContainerNameOn is NodeWorkload::containerNameOn() for the first instance.
func ContainerNameOn(ctx context.Context, w *models.NodeWorkload, node *models.Node) (string, error) {
	main, next := "coolify-"+w.UUID+"-main", "coolify-"+w.UUID+"-next"
	row, err := models.First[models.NodeContainer](ctx, "CASE WHEN state='running' THEN 0 ELSE 1 END, runtime_created_at DESC NULLS LAST, id DESC",
		"node_id=$1 AND node_workload_id=$2 AND name IN ($3,$4)", node.ID, w.ID, main, next)
	if err != nil {
		return "", err
	}
	if row == nil {
		return main, nil
	}
	return row.Name, nil
}

// VolumeWorkload is NodeVolume::backupWorkload(): the owner of the volume, or the first service that mounts a stack volume.
func VolumeWorkload(ctx context.Context, volume *models.NodeVolume) (*models.NodeWorkload, error) {
	if volume.NodeStackID != nil {
		return models.First[models.NodeWorkload](ctx, "id", "id IN (SELECT node_workload_id FROM node_volume_mounts WHERE node_volume_id=$1)", volume.ID)
	}
	if volume.NodeWorkloadID == nil {
		return nil, nil
	}
	return models.First[models.NodeWorkload](ctx, "", "id=$1", *volume.NodeWorkloadID)
}

// VolumeNode is the Node of a volume.
func VolumeNode(ctx context.Context, volume *models.NodeVolume) (*models.Node, error) {
	if volume.NodeID == nil {
		return nil, nil
	}
	return models.First[models.Node](ctx, "", "id=$1", *volume.NodeID)
}

// HasActiveMove tells whether a workload that uses the volume has an active move.
func HasActiveMove(ctx context.Context, volume *models.NodeVolume) (bool, error) {
	var ids []int64
	if volume.NodeStackID != nil {
		mounted, err := models.Select[int64](ctx, "SELECT node_workload_id FROM node_volume_mounts WHERE node_volume_id=$1", volume.ID)
		if err != nil {
			return false, err
		}
		for _, id := range mounted {
			if id != nil {
				ids = append(ids, *id)
			}
		}
	} else if volume.NodeWorkloadID != nil {
		ids = []int64{*volume.NodeWorkloadID}
	}
	if len(ids) == 0 {
		return false, nil
	}
	operations, err := models.List[models.NodeOperation](ctx, "id", "command_type=$1 AND status IN ($2,$3,$4,$5,$6)",
		"workload.move.v1", clusternode.Queued, clusternode.Dispatched, clusternode.Running, clusternode.Verifying, clusternode.Uncertain)
	if err != nil {
		return false, err
	}
	for _, operation := range operations {
		if operation.NodeWorkloadID != nil && slices.Contains(ids, *operation.NodeWorkloadID) {
			return true, nil
		}
		var request struct {
			Group []struct {
				WorkloadID int64 `json:"workload_id"`
			} `json:"group"`
		}
		if json.Unmarshal([]byte(operation.Request), &request) == nil {
			for _, member := range request.Group {
				if slices.Contains(ids, member.WorkloadID) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// StorageOf is BackupNodeVolume::storage() and DumpNodeDatabase::storage(): the storage must belong to the team of the workload.
func StorageOf(ctx context.Context, d *live.Deps, id *int64, team int64) (*backupstorage.Storage, error) {
	if id == nil || *id == 0 {
		return nil, &workload.Refusal{Message: StorageMessage}
	}
	list, err := backupstorage.Load(ctx, d, "id", "id = $1 AND team_id = $2", *id, team)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, &workload.Refusal{Message: StorageMessage}
	}
	if list[0].Unreadable {
		return nil, errors.New("The payload is invalid.")
	}
	return list[0], nil
}

// DatabaseStorageOf checks the storage of a database schedule in the team of the workload without decrypting it.
func DatabaseStorageOf(ctx context.Context, id *int64, team int64) (*models.S3Storage, error) {
	if id == nil || *id == 0 {
		return nil, &workload.Refusal{Message: StorageMessage}
	}
	storage, err := models.FirstOwned[models.S3Storage](ctx, team, "", "id=$2", *id)
	if err != nil {
		return nil, err
	}
	if storage == nil {
		return nil, &workload.Refusal{Message: StorageMessage}
	}
	return storage, nil
}

// Redact hides the secrets of the workload and its backup storages in text. It also hides presigned URLs.
func Redact(ctx context.Context, d *live.Deps, kind backupstorage.Kind, workloadID *int64, scheduleID int64, text string) string {
	text = RedactURLs(text)
	var secrets []string
	storages, err := backupstorage.Load(ctx, d, "id",
		"id = (SELECT s3_storage_id FROM "+kind.Schedules+" WHERE id = $1) OR id IN (SELECT s3_storage_id FROM "+kind.Destinations+" WHERE "+kind.DestinationID+" = $1)", scheduleID)
	if err != nil {
		return RedactionFailed
	}
	for _, storage := range storages {
		if storage.Unreadable {
			return RedactionFailed
		}
		secrets = append(secrets, storage.Key, storage.Secret)
	}
	if workloadID != nil && kind.Executions == backupstorage.Database.Executions {
		err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			variables, err := models.List[models.EnvironmentVariable](u.Ctx, "id",
				"resourceable_type=$1 AND resourceable_id=$2 AND key LIKE $3", NodeWorkloadClass(), *workloadID, "%PASSWORD%")
			if err != nil {
				return err
			}
			for _, variable := range variables {
				value, err := envvars.Value(u, variable)
				if err != nil {
					return err
				}
				if value != nil && *value != "" {
					secrets = append(secrets, *value)
				}
			}
			return nil
		})
		if err != nil {
			return RedactionFailed
		}
	}
	var locked []string
	for _, secret := range secrets {
		if strings.TrimSpace(secret) != "" {
			locked = append(locked, secret)
		}
	}
	return remote.Redact(text, nil, locked)
}

// AbandonDatabaseDump is DumpNodeDatabase::abandon(): it stops a dump on the Node and aborts the unfinished uploads of its key.
func AbandonDatabaseDump(ctx context.Context, d *live.Deps, backupID, executionID int64) {
	type loaded struct {
		backup    *models.ScheduledDatabaseBackup
		execution *models.ScheduledDatabaseBackupExecution
		workload  *models.NodeWorkload
		node      *models.Node
	}
	var l loaded
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		if l.backup, err = models.First[models.ScheduledDatabaseBackup](u.Ctx, "", "id=$1", backupID); err != nil || l.backup == nil {
			return err
		}
		if l.execution, err = models.First[models.ScheduledDatabaseBackupExecution](u.Ctx, "", "id=$1", executionID); err != nil || l.execution == nil {
			return err
		}
		if phpvalue.OrEmpty(l.execution.Filename) == "" || l.backup.DatabaseType != NodeWorkloadClass() {
			return nil
		}
		if l.workload, err = models.First[models.NodeWorkload](u.Ctx, "", "id=$1", l.backup.DatabaseID); err != nil || l.workload == nil {
			return err
		}
		l.node, err = FirstNode(u.Ctx, l.workload.ID)
		return err
	}); err != nil || l.workload == nil || l.execution == nil {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	if l.node != nil {
		engine := workload.Engine(l.workload)
		if engine != nil {
			container, err := ContainerNameOn(d.Write.Context(cleanup), l.workload, l.node)
			if err == nil {
				database := phpvalue.OrEmpty(l.execution.DatabaseName)
				if database == All {
					database = ""
				}
				command := &controlv1.Command{
					CommandType: protocol.CapabilityDatabaseDump,
					Payload: &controlv1.Command_DatabaseDump{DatabaseDump: &controlv1.DatabaseDumpRequest{
						DumpId: l.execution.UUID, ContainerName: container, Engine: engine.Type, Database: database, Abort: true,
					}},
				}
				_, _ = send(cleanup, clusternode.Link(), l.node.UUID, protocol.CapabilityDatabaseDump, command)
			}
		}
	}
	storage, err := StorageOf(ctx, d, l.backup.S3StorageID, l.workload.TeamID)
	if err == nil {
		abortCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
		defer cancel()
		abortUploads(abortCtx, d, storage, phpvalue.OrEmpty(l.execution.Filename))
	}
}

// AbandonVolumeBackup is BackupNodeVolume::abandon(): it stops a backup on the Node and aborts the unfinished uploads of its key.
func AbandonVolumeBackup(ctx context.Context, d *live.Deps, backupID, executionID int64) {
	type loaded struct {
		backup    *models.ScheduledVolumeBackup
		execution *models.ScheduledVolumeBackupExecution
		volume    *models.NodeVolume
		workload  *models.NodeWorkload
		node      *models.Node
	}
	var l loaded
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		if l.backup, err = models.First[models.ScheduledVolumeBackup](u.Ctx, "", "id=$1", backupID); err != nil || l.backup == nil {
			return err
		}
		if l.execution, err = models.First[models.ScheduledVolumeBackupExecution](u.Ctx, "", "id=$1", executionID); err != nil || l.execution == nil {
			return err
		}
		if phpvalue.OrEmpty(l.execution.Filename) == "" || l.backup.BackupableType != NodeVolumeClass() {
			return nil
		}
		if l.volume, err = models.First[models.NodeVolume](u.Ctx, "", "id=$1", l.backup.BackupableID); err != nil || l.volume == nil {
			return err
		}
		if l.workload, err = VolumeWorkload(u.Ctx, l.volume); err != nil || l.workload == nil {
			return err
		}
		l.node, err = VolumeNode(u.Ctx, l.volume)
		return err
	}); err != nil || l.workload == nil || l.execution == nil || l.volume == nil {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
	defer cancel()
	if l.node != nil {
		var stop string
		var timeout uint32
		if l.backup.StopDuringBackup && l.volume.NodeStackID == nil {
			if container, err := ContainerNameOn(d.Write.Context(cleanup), l.workload, l.node); err == nil {
				stop, timeout = container, 120
			}
		}
		command := &controlv1.Command{
			CommandType: protocol.CapabilityVolumeBackup,
			Payload: &controlv1.Command_VolumeBackup{VolumeBackup: &controlv1.VolumeBackupRequest{
				BackupId: l.execution.UUID, VolumeName: PodmanName(l.volume), StopContainer: stop, StopTimeoutSeconds: timeout, Abort: true,
			}},
		}
		_, _ = send(cleanup, clusternode.Link(), l.node.UUID, protocol.CapabilityVolumeBackup, command)
	}
	storage, err := StorageOf(ctx, d, l.backup.S3StorageID, l.workload.TeamID)
	if err == nil {
		abortCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
		defer cancel()
		abortUploads(abortCtx, d, storage, phpvalue.OrEmpty(l.execution.Filename))
	}
}
