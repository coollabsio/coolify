package noderestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/databaseimport"
	"app/internal/handoff"
	"app/internal/nodebackup"
	"app/internal/nodelink"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

// Source is the import source of ImportNodeDatabase::queue(). It is the array of the job arguments.
type Source struct {
	Type        string `json:"type"`
	UploadID    string `json:"upload_id,omitempty"`
	S3StorageID int64  `json:"s3_storage_id,omitempty"`
	Path        string `json:"path,omitempty"`
	DumpAll     bool   `json:"dump_all,omitempty"`
}

// QueueImport checks the source and queues the import. The caller loaded the workload of the team and authorized update.
func QueueImport(u *apiwrite.Unit, w *models.NodeWorkload, source Source, requestedBy int64, mayUseTeamCredentials bool) (string, error) {
	if !Supports(w) {
		return "", fail(http.StatusBadRequest, "Imports are not available for this database type.")
	}
	if _, err := NodeImport(u.Ctx, w); err != nil {
		return "", err
	}
	if err := ensureNotMoving(u.Ctx, w); err != nil {
		return "", err
	}
	cache, err := u.Cache()
	if err != nil {
		return "", err
	}
	if activeImport, err := ImportActive(u.Ctx, cache, w.ID); err != nil {
		return "", err
	} else if activeImport {
		return "", fail(http.StatusBadRequest, "An import of this database is already running.")
	}
	if activeRestore, err := RestoreActive(u.Ctx, cache, w.ID); err != nil {
		return "", err
	} else if activeRestore {
		return "", fail(http.StatusBadRequest, "A restore of this database is running. Import after it finishes.")
	}
	label := ""
	switch source.Type {
	case "upload":
		upload, err := StagedUpload(w, &source.UploadID)
		if err != nil {
			return "", err
		}
		if upload == nil {
			return "", fail(http.StatusBadRequest, "The uploaded file does not exist anymore. Upload it again.")
		}
		label = upload.Filename
	case "s3":
		_, key, err := S3Key(u.Ctx, w, source.S3StorageID, source.Path, mayUseTeamCredentials)
		if err != nil {
			return "", err
		}
		label = key
	case "server":
		// The caller already checked the file with InspectHostFile, and the job checks it again.
		if err := checkHostPath(source.Path, mayUseTeamCredentials); err != nil {
			return "", err
		}
		label = source.Path
	default:
		return "", fail(http.StatusBadRequest, "The import source is invalid.")
	}
	importID := phpvalue.UUID()
	if err := writeFreshState(u.Ctx, cache, importKey(w.ID), []any{
		"import_id", importID, "state", "queued", "source", source.Type, "file", label, "requested_by", requestedBy,
		"bytes_done", int64(0), "bytes_total", int64(0), "error", "",
	}, u.Now()); err != nil {
		return "", err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\ImportNodeDatabaseJob`, Args: handoff.Args{"workloadId": w.ID, "source": source}})
	return importID, nil
}

var databaseNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)

// requestDatabase is ImportNodeDatabase::requestDatabase().
func requestDatabase(ctx context.Context, s *apiwrite.Service, w *models.NodeWorkload, format string, dumpAll bool) (string, error) {
	engine := workload.Engine(w)
	if engine == nil || engine.DatabaseKey == "" {
		return "", nil
	}
	postgresArchive := engine.Type == "postgresql" && format == "dump"
	if dumpAll && !postgresArchive {
		return "", nil
	}
	database := ""
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		fresh, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", w.ID)
		if err != nil {
			return err
		}
		if fresh == nil {
			return fail(http.StatusBadRequest, "The database no longer exists.")
		}
		credentials, err := workload.ReadCredentials(u, fresh)
		if err != nil {
			return err
		}
		database = credentials.Values[engine.DatabaseKey]
		return nil
	})
	if err != nil {
		return "", err
	}
	if !databaseNamePattern.MatchString(database) {
		return "", fail(http.StatusBadRequest, "The database name in %s is empty or has characters that an import does not allow.", engine.DatabaseKey)
	}
	return database, nil
}

func mayUseTeamCredentials(ctx context.Context, w *models.NodeWorkload, user *int64) (bool, error) {
	if user == nil {
		return false, nil
	}
	type row struct {
		Role   string  `db:"role"`
		Access *string `db:"access"`
	}
	rows, err := models.Select[row](ctx, "SELECT role, access FROM team_user WHERE user_id=$1 AND team_id=$2 ORDER BY id LIMIT 1", *user, w.TeamID)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	var grants []byte
	if rows[0].Access != nil {
		grants = []byte(*rows[0].Access)
	}
	return access.Member(*user, w.TeamID, rows[0].Role, grants).CanUseTeamCredentials(), nil
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// RunImport is ImportNodeDatabase::handle().
func RunImport(ctx context.Context, s *apiwrite.Service, link nodelink.Link, w *models.NodeWorkload, source Source, deadline time.Time) error {
	ctx = s.Context(ctx)
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error { return ensureNotMoving(u.Ctx, w) }); err != nil {
		return err
	}
	engine := workload.Engine(w)
	if engine == nil || !engine.Dumps {
		return fail(http.StatusBadRequest, "Imports are not available for this database type.")
	}
	node, err := NodeImport(ctx, w)
	if err != nil {
		return err
	}
	cache, err := s.Cache()
	if err != nil {
		return err
	}
	unlock, locked, err := cache.Lock(ctx, databaseimport.ImportLock(w.UUID), (TimeoutSeconds+300)*time.Second)
	if err != nil {
		return err
	}
	if !locked {
		return fail(http.StatusBadRequest, "The staged uploads of this database are being cleaned up. Try again in a minute.")
	}
	defer unlock()

	state, err := ReadImportState(ctx, cache, w.ID)
	if err != nil {
		return err
	}

	// The access of the user can change while the job waits.
	canUse, err := mayUseTeamCredentials(ctx, w, state.RequestedBy)
	if err != nil {
		return err
	}

	transferID, hostPath := "", ""
	stagedDirectory := ""
	defer func() {
		if stagedDirectory != "" {
			_ = os.RemoveAll(stagedDirectory)
		}
	}()

	var fileInfo FileInfo
	var size int64
	var sha256Text string
	urlFunc := func() (string, error) { return "", nil }
	switch source.Type {
	case "upload":
		relative, err := StagedDirectory(w, source.UploadID)
		if err != nil {
			return err
		}
		stagedDirectory = databaseimport.StoragePath(relative)
		upload, err := StagedUpload(w, &source.UploadID)
		if err != nil {
			return err
		}
		if upload == nil {
			return fail(http.StatusBadRequest, "The uploaded file does not exist anymore. Upload it again.")
		}
		path := filepath.Join(stagedDirectory, "restore")
		info, err := os.Stat(path)
		if err != nil {
			return fail(http.StatusBadRequest, "The uploaded file does not exist anymore. Upload it again.")
		}
		fileInfo = FileInfo{Compression: upload.Compression, Format: upload.Format}
		size = info.Size()
		sha256Text, err = hashFile(path)
		if err != nil {
			return err
		}
		transferID = "import-" + randomHex(16)
		if err := link.Offer(ctx, node.UUID, transferID, strings.TrimPrefix(relative, "upload/imports/")+"/restore"); err != nil {
			return fail(http.StatusBadRequest, "Coolify could not prepare the file for the server. Try again.")
		}
	case "server":
		hostPath = source.Path
		if fileInfo, size, err = InspectHostFile(ctx, s, link, w, hostPath, canUse); err != nil {
			return err
		}
	case "s3":
		var row *models.S3Storage
		var key string
		err = s.InTx(ctx, func(u *apiwrite.Unit) error {
			var err error
			row, key, err = S3Key(u.Ctx, w, source.S3StorageID, source.Path, canUse)
			return err
		})
		if err != nil {
			return err
		}
		fileInfo, size, sha256Text, err = InspectS3Object(ctx, s, w, row, key)
		if err != nil {
			return err
		}
		rowCopy, keyCopy := row, key
		urlFunc = func() (string, error) {
			storage, err := loadS3(ctx, s, rowCopy)
			if err != nil {
				return "", fail(http.StatusBadRequest, "The S3 storage cannot be read.")
			}
			return PresignS3Get(storage, keyCopy, nowOf(s), 60*time.Minute)
		}
	default:
		return fail(http.StatusBadRequest, "The import source is invalid.")
	}

	if err := EnsureRestorableStartCommand(ctx, s, link, w.ID, engine, deadline, state.RequestedBy); err != nil {
		return err
	}
	container, err := nodebackup.ContainerNameOn(ctx, w, node)
	if err != nil {
		return err
	}
	database, err := requestDatabase(ctx, s, w, fileInfo.Format, source.DumpAll)
	if err != nil {
		return err
	}
	request := &controlv1.DatabaseRestoreRequest{
		RestoreId:     "import-" + randomHex(12),
		ContainerName: container,
		Engine:        engine.Type,
		Database:      database,
		Sha256:        sha256Text,
		ArchiveBytes:  uint64(max(0, size)),
		TransferId:    transferID,
		Compression:   fileInfo.Compression,
		Format:        fileInfo.Format,
		HostPath:      hostPath,
	}
	if err := UpdateImport(ctx, cache, w.ID, map[string]any{"state": "running", "bytes_total": size}, nowOf(s)); err != nil {
		return err
	}
	connectionErrors := 0
	for {
		if !nowOf(s).Before(deadline) {
			return fail(http.StatusBadRequest, "The import did not finish within one hour.")
		}
		url, err := urlFunc()
		if err != nil {
			return err
		}
		answer, err := sendImport(ctx, link, node, request, url)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if isConnectionError(err) {
				connectionErrors++
				if connectionErrors >= 5 {
					return fail(http.StatusBadRequest, "Coolify cannot reach the server.")
				}
				if sleepErr := phpvalue.Sleep(ctx, PollSeconds*time.Second); sleepErr != nil {
					return sleepErr
				}
				continue
			}
			return err
		}
		connectionErrors = 0
		if err := UpdateImport(ctx, cache, w.ID, map[string]any{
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
			return fail(http.StatusBadRequest, "The file could not be imported: %s", Redact(reason))
		}
		if err := phpvalue.Sleep(ctx, PollSeconds*time.Second); err != nil {
			return err
		}
	}
}

func sendImport(ctx context.Context, link nodelink.Link, node *models.Node, request *controlv1.DatabaseRestoreRequest, url string) (restoreState, error) {
	payload := &controlv1.DatabaseRestoreRequest{
		RestoreId: request.RestoreId, ContainerName: request.ContainerName, Engine: request.Engine, Database: request.Database,
		Url: url, Sha256: request.Sha256, ArchiveBytes: request.ArchiveBytes, Compression: request.Compression,
		Format: request.Format, TransferId: request.TransferId, HostPath: request.HostPath,
	}
	command := &controlv1.Command{
		CommandType: protocol.CapabilityDatabaseImport,
		Payload:     &controlv1.Command_DatabaseRestore{DatabaseRestore: payload},
	}
	if request.HostPath != "" {
		command.CommandType = protocol.CapabilityDatabaseImportHostFile
	}
	return sendDatabaseCommand(ctx, link, node, command, "database.import")
}
