package noderestore

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodebackup"
	"app/internal/nodeengine"
	"app/internal/nodelink"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

type restoreState struct {
	State      string
	BytesTotal int64
	BytesDone  int64
	Error      string
}

// restoreCheckIn is RestoreNodeDatabase::check(). It checks the execution and its schedule in the team of the database.
func restoreCheckIn(u *apiwrite.Unit, w *models.NodeWorkload, executionID int64) (*models.ScheduledDatabaseBackupExecution, *models.ScheduledDatabaseBackup, error) {
	wrong := fail(http.StatusBadRequest, "The backup does not belong to this database.")
	execution, err := models.First[models.ScheduledDatabaseBackupExecution](u.Ctx, "", "id=$1", executionID)
	if err != nil {
		return nil, nil, err
	}
	if execution == nil {
		return nil, nil, wrong
	}
	schedule, err := models.First[models.ScheduledDatabaseBackup](u.Ctx, "", "id=$1", execution.ScheduledDatabaseBackupID)
	if err != nil {
		return nil, nil, err
	}
	if schedule == nil || schedule.DatabaseType != `App\Models\NodeWorkload` || schedule.DatabaseID != w.ID || schedule.TeamID != w.TeamID {
		return nil, nil, wrong
	}
	if !Supports(w) {
		return nil, nil, fail(http.StatusBadRequest, "Dump backups are not available for this database.")
	}
	live, err := models.Exists[models.DatabaseBackupS3Replica](u.Ctx,
		"execution_id=$1 AND s3_uploaded AND NOT s3_storage_deleted", execution.ID)
	if err != nil {
		return nil, nil, err
	}
	sha := stringValue(execution.SHA256)
	if execution.Status != "success" || !live || !sha256Pattern.MatchString(sha) || strings.TrimSpace(stringValue(execution.Filename)) == "" {
		return nil, nil, fail(http.StatusBadRequest, "Only a successful backup with a copy in S3 can be restored.")
	}
	return execution, schedule, nil
}

// QueueRestore checks the execution and queues its restore. The caller loaded the workload of the team and authorized update.
func QueueRestore(u *apiwrite.Unit, w *models.NodeWorkload, executionID int64, requestedBy int64) error {
	execution, _, err := restoreCheckIn(u, w, executionID)
	if err != nil {
		return err
	}
	if err := ensureNotMoving(u.Ctx, w); err != nil {
		return err
	}
	cache, err := u.Cache()
	if err != nil {
		return err
	}
	if activeRestore, err := RestoreActive(u.Ctx, cache, w.ID); err != nil {
		return err
	} else if activeRestore {
		return fail(http.StatusBadRequest, "A restore of this database is already running.")
	}
	if activeImport, err := ImportActive(u.Ctx, cache, w.ID); err != nil {
		return err
	} else if activeImport {
		return fail(http.StatusBadRequest, "An import of this database is running. Restore after it finishes.")
	}
	if err := UpdateRestore(u.Ctx, cache, w.ID, map[string]any{
		"state": "queued", "execution_uuid": execution.UUID, "database": stringValue(execution.DatabaseName),
		"requested_by": requestedBy, "bytes_done": 0, "bytes_total": intValue(execution.Size), "error": "",
	}, u.Now()); err != nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\RestoreNodeDatabaseJob`, Args: handoff.Args{"workloadId": w.ID, "executionId": execution.ID}})
	return nil
}

func restoreStorage(ctx context.Context, s *apiwrite.Service, w *models.NodeWorkload, executionID int64) (*models.S3Storage, error) {
	var row *models.S3Storage
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		row, err = models.FirstOwned[models.S3Storage](u.Ctx, w.TeamID, "id",
			"id IN (SELECT s3_storage_id FROM database_backup_s3_replicas WHERE execution_id=$2 AND s3_uploaded AND NOT s3_storage_deleted)", executionID)
		return err
	})
	if err != nil {
		return nil, err
	}
	if row == nil || row.Type != "s3" {
		return nil, fail(http.StatusBadRequest, "The S3 storage of this backup does not exist or belongs to another team.")
	}
	return row, nil
}

// RunRestore is RestoreNodeDatabase::handle().
func RunRestore(ctx context.Context, s *apiwrite.Service, link nodelink.Link, w *models.NodeWorkload, executionID int64, deadline time.Time) error {
	ctx = s.Context(ctx)
	var execution *models.ScheduledDatabaseBackupExecution
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		execution, _, err = restoreCheckIn(u, w, executionID)
		if err != nil {
			return err
		}
		return ensureNotMoving(u.Ctx, w)
	})
	if err != nil {
		return err
	}
	engine := workload.Engine(w)
	if engine == nil {
		return fail(http.StatusBadRequest, "Dump backups are not available for this database.")
	}
	node, err := NodeRestore(ctx, w)
	if err != nil {
		return err
	}
	s3Row, err := restoreStorage(ctx, s, w, execution.ID)
	if err != nil {
		return err
	}
	cache, err := s.Cache()
	if err != nil {
		return err
	}
	state, err := ReadRestoreState(ctx, cache, w.ID)
	if err != nil {
		return err
	}
	var requester *int64
	if state.RequestedBy > 0 {
		value := state.RequestedBy
		requester = &value
	}
	if err := EnsureRestorableStartCommand(ctx, s, link, w.ID, engine, deadline, requester); err != nil {
		return err
	}
	container, err := nodebackup.ContainerNameOn(ctx, w, node)
	if err != nil {
		return err
	}
	database := stringValue(execution.DatabaseName)
	if database == "all" {
		database = ""
	}
	request := &controlv1.DatabaseRestoreRequest{
		RestoreId:     execution.UUID + "-" + randomHex(4),
		ContainerName: container,
		Engine:        engine.Type,
		Database:      database,
		Sha256:        stringValue(execution.SHA256),
		ArchiveBytes:  uint64(max(0, intValue(execution.Size))),
	}
	storage, err := outbound.LoadStorage(ctx, s.DB, s.Crypt, s3Row.ID)
	if err != nil {
		return fail(http.StatusBadRequest, "The S3 storage of this backup does not exist or belongs to another team.")
	}
	connectionErrors := 0
	for {
		if !nowOf(s).Before(deadline) {
			return fail(http.StatusBadRequest, "The restore did not finish within the timeout of the backup schedule.")
		}
		url, err := PresignS3Get(storage, stringValue(execution.Filename), nowOf(s), 60*time.Minute)
		if err != nil {
			return err
		}
		answer, err := sendRestore(ctx, link, node, request, url)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if isConnectionError(err) {
				connectionErrors++
				if connectionErrors >= 5 {
					return errors.New(Redact(err.Error()))
				}
				if sleepErr := phpvalue.Sleep(ctx, PollSeconds*time.Second); sleepErr != nil {
					return sleepErr
				}
				continue
			}
			return err
		}
		connectionErrors = 0
		if err := UpdateRestore(ctx, cache, w.ID, map[string]any{
			"state": "running", "bytes_done": answer.BytesDone, "bytes_total": answer.BytesTotal,
		}, nowOf(s)); err != nil {
			return err
		}
		switch answer.State {
		case "succeeded":
			return nil
		case "failed":
			reason := answer.Error
			if reason == "" {
				reason = "Sentinel reported no reason."
			}
			return fail(http.StatusBadRequest, "The backup could not be restored: %s", Redact(reason))
		}
		if err := phpvalue.Sleep(ctx, PollSeconds*time.Second); err != nil {
			return err
		}
	}
}

func isConnectionError(err error) bool {
	if errors.Is(err, nodelink.ErrOffline) || errors.Is(err, nodelink.ErrDisconnected) || errors.Is(err, nodelink.ErrOutcomeUnknown) {
		return true
	}
	var failure *nodelink.Failure
	if errors.As(err, &failure) {
		return false
	}
	if errors.Is(err, nodelink.ErrUnsupported) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var connection *outbound.ConnectionError
	return errors.As(err, &connection)
}

func sendRestore(ctx context.Context, link nodelink.Link, node *models.Node, request *controlv1.DatabaseRestoreRequest, url string) (restoreState, error) {
	payload := &controlv1.DatabaseRestoreRequest{
		RestoreId: request.RestoreId, ContainerName: request.ContainerName, Engine: request.Engine, Database: request.Database,
		Url: url, Sha256: request.Sha256, ArchiveBytes: request.ArchiveBytes, Compression: request.Compression,
		Format: request.Format, TransferId: request.TransferId, HostPath: request.HostPath,
	}
	command := &controlv1.Command{
		CommandType: protocol.CapabilityDatabaseRestore,
		Payload:     &controlv1.Command_DatabaseRestore{DatabaseRestore: payload},
	}
	return sendDatabaseCommand(ctx, link, node, command, "database.restore")
}

func sendDatabaseCommand(ctx context.Context, link nodelink.Link, node *models.Node, command *controlv1.Command, verb string) (restoreState, error) {
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := nodelink.Send(callCtx, link, node.UUID, command)
	if err != nil {
		switch {
		case errors.Is(err, nodelink.ErrUnsupported):
			return restoreState{}, fail(http.StatusBadRequest, "The server does not support %s. Upgrade Sentinel and try again.", verb)
		case errors.Is(err, nodelink.ErrOffline), errors.Is(err, nodelink.ErrDisconnected), errors.Is(err, nodelink.ErrOutcomeUnknown):
			return restoreState{}, err
		default:
			var failure *nodelink.Failure
			if errors.As(err, &failure) {
				message := strings.TrimSpace(failure.Message)
				if message == "" {
					message = "Sentinel refused the command without a reason."
				}
				return restoreState{}, errors.New(Redact(message))
			}
			if errors.Is(err, context.DeadlineExceeded) {
				return restoreState{}, err
			}
			return restoreState{}, errors.New(Redact(err.Error()))
		}
	}
	invalid := "Sentinel returned an invalid database " + strings.TrimPrefix(verb, "database.") + " state."
	if result.GetCommandId() != command.GetCommandId() {
		return restoreState{}, errors.New(invalid)
	}
	state := result.GetDatabaseRestore()
	if state == nil {
		return restoreState{}, errors.New(invalid)
	}
	if state.State != "running" && state.State != "succeeded" && state.State != "failed" {
		return restoreState{}, errors.New(invalid)
	}
	if state.BytesTotal > math.MaxInt64 || state.BytesDone > math.MaxInt64 || len(state.Error) > 4000 {
		return restoreState{}, errors.New(invalid)
	}
	return restoreState{State: state.State, BytesTotal: int64(state.BytesTotal), BytesDone: int64(state.BytesDone), Error: Redact(state.Error)}, nil
}

func commandOf(configuration *apiwrite.Map) []string {
	list, _ := configuration.Get("command").([]any)
	command := make([]string, 0, len(list))
	for _, item := range list {
		command = append(command, apiwrite.String(item))
	}
	return command
}

// blockedDeployed tells whether the start command of the last successful deployment blocks a restore.
func blockedDeployed(u *apiwrite.Unit, w *models.NodeWorkload) (bool, error) {
	operation, err := models.First[models.NodeOperation](u.Ctx, "id DESC",
		"node_workload_id=$1 AND command_type='workload.deploy.v1' AND status='succeeded'", w.ID)
	if err != nil || operation == nil || operation.NodeWorkloadRevisionID == nil {
		return false, err
	}
	revision, err := models.First[models.NodeWorkloadRevision](u.Ctx, "", "id=$1", *operation.NodeWorkloadRevisionID)
	if err != nil || revision == nil {
		return false, err
	}
	configuration, err := workload.ReadRevisionConfiguration(u, revision)
	if err != nil {
		return false, err
	}
	engine := workload.Engine(w)
	return engine != nil && engine.BlocksRestore(commandOf(configuration)), nil
}

// EnsureRestorableStartCommand is RestoreNodeDatabase::ensureRestorableStartCommand(). It deploys the database again when
// its start command is an earlier one that cannot restore a dump.
func EnsureRestorableStartCommand(ctx context.Context, s *apiwrite.Service, link nodelink.Link, workloadID int64, engine *nodeengine.Engine, deadline time.Time, requester *int64) error {
	if engine == nil || !engine.Dumps {
		return nil
	}
	var blocked bool
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		w, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
		if err != nil || w == nil {
			if err == nil {
				err = fail(http.StatusBadRequest, "The database no longer exists.")
			}
			return err
		}
		blocked, err = blockedDeployed(u, w)
		return err
	})
	if err != nil || !blocked {
		return err
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		w, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil || w == nil {
			if err == nil {
				err = fail(http.StatusBadRequest, "The database no longer exists.")
			}
			return err
		}
		latest, err := models.First[models.NodeWorkloadRevision](u.Ctx, "id DESC", "node_workload_id=$1", w.ID)
		if err != nil {
			return err
		}
		if latest == nil {
			return fail(http.StatusBadRequest, "The database has no image to deploy.")
		}
		configuration, err := workload.ReadRevisionConfiguration(u, latest)
		if err != nil {
			return err
		}
		current := engine
		command := commandOf(configuration)
		if current.BlocksRestore(command) {
			if !current.EarlierCommand(command) {
				return fail(http.StatusBadRequest, `The start command of this database does not allow a restore. Add "--enable-debug-command local" to the start command, redeploy the database, and restore again.`)
			}
			if err := workload.SaveCommand(u, w, current.Command); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	deployment, err := workload.Deploy(ctx, s, link, workloadID, requester)
	if err != nil {
		return err
	}
	if deployment == nil || deployment.Operation == nil {
		return fail(http.StatusBadRequest, "The database could not be deployed again with the start command that a restore needs. Redeploy the database and restore again.")
	}
	if deployment.Created {
		if err := workload.Run(ctx, s, link, deployment.Operation.ID); err != nil {
			return err
		}
	}
	operationID := deployment.Operation.ID
	var lastError string
	for {
		status := ""
		err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			operation, err := models.First[models.NodeOperation](u.Ctx, "", "id=$1", operationID)
			if err != nil || operation == nil {
				return err
			}
			status = operation.Status
			if operation.Error != nil {
				lastError = *operation.Error
			}
			return nil
		})
		if err != nil {
			return err
		}
		if status == "" || clusternode.Final(status) || !nowOf(s).Before(deadline) {
			break
		}
		if err := phpvalue.Sleep(ctx, PollSeconds*time.Second); err != nil {
			return err
		}
	}
	var stillBlocked bool
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		w, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
		if err != nil || w == nil {
			return err
		}
		stillBlocked, err = blockedDeployed(u, w)
		return err
	})
	if err != nil {
		return err
	}
	if stillBlocked {
		message := "The database could not be deployed again with the start command that a restore needs. Redeploy the database and restore again."
		if text := strings.TrimSpace(lastError); text != "" {
			message += " " + text
		}
		return fail(http.StatusBadRequest, "%s", strings.TrimSpace(message))
	}
	return nil
}
