// Package noderestore restores a dump and imports a file into a cluster database (decisions 0010 and 0034). The caller loads
// the workload with the team of the user and checks the access level. Commands go to the Node through nodelink.
package noderestore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodebackup"
	"app/internal/phpserialize"
	"app/internal/remote"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

// The constants of ImportNodeDatabase and RestoreNodeDatabase.
const (
	Capability         = protocol.CapabilityDatabaseImport
	HostFileCapability = protocol.CapabilityDatabaseImportHostFile
	MaxBytes           = 10 * 1024 * 1024 * 1024
	UploadReserveBytes = 2 * 1024 * 1024 * 1024
	ScanBytes          = 50 * 1024 * 1024
	TimeoutSeconds     = 3600
	PollSeconds        = 2
	StateHours         = 24
)

// RefusedFormatMessage is ImportNodeDatabase::REFUSED_FORMAT_MESSAGE.
const RefusedFormatMessage = "ZIP, TAR, BZ2, and XZ files cannot be imported into a cluster database. Extract or decompress the file, or compress it with gzip, and upload it again."

// OwnBackupsOnlyMessage is StartDatabaseImport::OWN_BACKUPS_ONLY_MESSAGE.
const OwnBackupsOnlyMessage = "You can import only backups of this database. Importing other files needs write access on the whole team."

// Error is a refusal for the user, with the HTTP status of the controller of an upload.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

func fail(status int, format string, args ...any) *Error {
	return &Error{Status: status, Message: fmt.Sprintf(format, args...)}
}

// Redact replaces presigned URLs in text that is stored or shown.
func Redact(text string) string { return nodebackup.RedactURLs(text) }

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func validUUID(value string) bool { return uuidPattern.MatchString(value) }

func randomHex(byteCount int) string {
	raw := make([]byte, byteCount)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func nowOf(s *apiwrite.Service) time.Time {
	if s != nil && s.Clock != nil {
		return s.Clock().UTC()
	}
	return time.Now().UTC()
}

// Supports tells whether imports and restores run for the database type.
func Supports(w *models.NodeWorkload) bool {
	engine := workload.Engine(w)
	return engine != nil && engine.Dumps
}

func ensureCapability(node *models.Node, capability string) error {
	if supported, known := clusternode.Supports(node, capability); !known || !supported {
		return fail(http.StatusBadRequest, "Server %s does not support %s. Upgrade Sentinel and try again.", node.Name, capability)
	}
	return nil
}

// NodeImport is the Node of the database, checked for database.import.v1.
func NodeImport(ctx context.Context, w *models.NodeWorkload) (*models.Node, error) {
	node, err := nodebackup.DataNode(ctx, w.ID)
	if err != nil {
		return nil, err
	}
	if node == nil {
		return nil, fail(http.StatusBadRequest, "The database has no server. Deploy it first.")
	}
	if err := ensureCapability(node, Capability); err != nil {
		return nil, err
	}
	return node, nil
}

// NodeRestore is the Node of the database, checked for database.dump.v1 and database.restore.v1.
func NodeRestore(ctx context.Context, w *models.NodeWorkload) (*models.Node, error) {
	node, err := nodebackup.DataNode(ctx, w.ID)
	if err != nil {
		return nil, err
	}
	if node == nil {
		return nil, fail(http.StatusBadRequest, "The database has no server. Deploy it first.")
	}
	for _, capability := range []string{protocol.CapabilityDatabaseDump, protocol.CapabilityDatabaseRestore} {
		if err := ensureCapability(node, capability); err != nil {
			return nil, err
		}
	}
	return node, nil
}

// NodeSupports tells whether the Node of the database reported a capability.
func NodeSupports(ctx context.Context, w *models.NodeWorkload, capability string) (bool, error) {
	node, err := nodebackup.DataNode(ctx, w.ID)
	if err != nil || node == nil {
		return false, err
	}
	supported, known := clusternode.Supports(node, capability)
	return known && supported, nil
}

func ensureNotMoving(ctx context.Context, w *models.NodeWorkload) error {
	moving, err := models.Exists[models.NodeOperation](ctx,
		"node_workload_id=$1 AND command_type='workload.move.v1' AND status IN ('queued','dispatched','running','verifying','uncertain')", w.ID)
	if err != nil {
		return err
	}
	if moving {
		return fail(http.StatusBadRequest, "The database is moving to another server. Wait until the move finishes.")
	}
	return nil
}

// LockKey is the shared lock of the restores and imports of a database.
func LockKey(workloadID int64) string {
	return "node-database-restore-" + strconv.FormatInt(workloadID, 10)
}

// stateStore is the cache that stores PHP arrays.
type stateStore interface {
	GetValue(ctx context.Context, key string) (*phpserialize.Value, error)
	PutValue(ctx context.Context, key string, value any, ttl time.Duration) error
}

func readValue(ctx context.Context, cache remote.Cache, key string) (*phpserialize.Value, error) {
	if store, ok := cache.(stateStore); ok {
		return store.GetValue(ctx, key)
	}
	raw, found, err := cache.Get(ctx, key)
	if err != nil || !found {
		return nil, err
	}
	return phpserialize.FromCache(raw)
}

func writeValue(ctx context.Context, cache remote.Cache, key string, value *phpserialize.Value, ttl time.Duration) error {
	if store, ok := cache.(stateStore); ok {
		return store.PutValue(ctx, key, value, ttl)
	}
	return cache.Put(ctx, key, value.ForCache(), ttl)
}

// RestoreState is RestoreNodeDatabase::state().
type RestoreState struct {
	Exists        bool
	State         string
	ExecutionUUID string
	Database      string
	RequestedBy   *int64 // nil without a user. The root user has the ID 0.
	BytesDone     int64
	BytesTotal    int64
	Error         string
	UpdatedAt     string
}

// ImportStateData is ImportNodeDatabase::state().
type ImportStateData struct {
	Exists      bool
	ImportID    string
	State       string
	Source      string
	File        string
	RequestedBy *int64 // nil without a user. The root user has the ID 0.
	BytesDone   int64
	BytesTotal  int64
	Error       string
	UpdatedAt   string
}

func restoreKey(workloadID int64) string {
	return "node-database-restore:" + strconv.FormatInt(workloadID, 10)
}
func importKey(workloadID int64) string {
	return "node-database-import:" + strconv.FormatInt(workloadID, 10)
}

func valueText(v *phpserialize.Value, key string) string {
	if v == nil {
		return ""
	}
	text, _ := v.Get(key).Str()
	return text
}

func valueInt(v *phpserialize.Value, key string) int64 {
	if v == nil {
		return 0
	}
	number, _ := v.Get(key).Integer()
	return number
}

func valueID(v *phpserialize.Value, key string) *int64 {
	if number, ok := v.Get(key).Integer(); ok {
		return &number
	}
	return nil
}

// ReadRestoreState reads the state of the last restore of the database.
func ReadRestoreState(ctx context.Context, cache remote.Cache, workloadID int64) (RestoreState, error) {
	value, err := readValue(ctx, cache, restoreKey(workloadID))
	if err != nil || value == nil || value.Kind() != phpserialize.Array {
		return RestoreState{}, err
	}
	return RestoreState{
		Exists: true, State: valueText(value, "state"), ExecutionUUID: valueText(value, "execution_uuid"),
		Database: valueText(value, "database"), RequestedBy: valueID(value, "requested_by"),
		BytesDone: valueInt(value, "bytes_done"), BytesTotal: valueInt(value, "bytes_total"),
		Error: valueText(value, "error"), UpdatedAt: valueText(value, "updated_at"),
	}, nil
}

// ReadImportState reads the state of the last import of the database.
func ReadImportState(ctx context.Context, cache remote.Cache, workloadID int64) (ImportStateData, error) {
	value, err := readValue(ctx, cache, importKey(workloadID))
	if err != nil || value == nil || value.Kind() != phpserialize.Array {
		return ImportStateData{}, err
	}
	return ImportStateData{
		Exists: true, ImportID: valueText(value, "import_id"), State: valueText(value, "state"),
		Source: valueText(value, "source"), File: valueText(value, "file"), RequestedBy: valueID(value, "requested_by"),
		BytesDone: valueInt(value, "bytes_done"), BytesTotal: valueInt(value, "bytes_total"),
		Error: valueText(value, "error"), UpdatedAt: valueText(value, "updated_at"),
	}, nil
}

func active(state string) bool { return state == "queued" || state == "running" }

// RestoreActive tells whether a restore of the database is queued or running.
func RestoreActive(ctx context.Context, cache remote.Cache, workloadID int64) (bool, error) {
	state, err := ReadRestoreState(ctx, cache, workloadID)
	return active(state.State), err
}

// ImportActive tells whether an import of the database is queued or running.
func ImportActive(ctx context.Context, cache remote.Cache, workloadID int64) (bool, error) {
	state, err := ReadImportState(ctx, cache, workloadID)
	return active(state.State), err
}

func mergeState(ctx context.Context, cache remote.Cache, key string, values map[string]any, now time.Time) error {
	value, err := readValue(ctx, cache, key)
	if err != nil {
		return err
	}
	if value == nil || value.Kind() != phpserialize.Array {
		value = phpserialize.List()
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		value.Set(name, phpserialize.From(values[name]))
	}
	value.Set("updated_at", phpserialize.Text(phptimeISO(now)))
	return writeValue(ctx, cache, key, value, StateHours*time.Hour)
}

func writeFreshState(ctx context.Context, cache remote.Cache, key string, pairs []any, now time.Time) error {
	value := phpserialize.List()
	for i := 0; i+1 < len(pairs); i += 2 {
		value.Set(pairs[i].(string), phpserialize.From(pairs[i+1]))
	}
	value.Set("updated_at", phpserialize.Text(phptimeISO(now)))
	return writeValue(ctx, cache, key, value, StateHours*time.Hour)
}

func phptimeISO(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05-07:00") }

// UpdateRestore records values in the state of the restore.
func UpdateRestore(ctx context.Context, cache remote.Cache, workloadID int64, values map[string]any, now time.Time) error {
	return mergeState(ctx, cache, restoreKey(workloadID), values, now)
}

// UpdateImport records values in the state of the import.
func UpdateImport(ctx context.Context, cache remote.Cache, workloadID int64, values map[string]any, now time.Time) error {
	return mergeState(ctx, cache, importKey(workloadID), values, now)
}

// RecordRestoreSuccess records the successful end of a restore job.
func RecordRestoreSuccess(ctx context.Context, cache remote.Cache, workloadID int64, now time.Time) error {
	return UpdateRestore(ctx, cache, workloadID, map[string]any{"state": "succeeded", "error": ""}, now)
}

// RecordRestoreFailure records the end of a restore job.
func RecordRestoreFailure(ctx context.Context, cache remote.Cache, workloadID int64, message string, now time.Time) error {
	return UpdateRestore(ctx, cache, workloadID, map[string]any{"state": "failed", "error": Redact(message)}, now)
}

// RecordImportSuccess records the successful end of an import job.
func RecordImportSuccess(ctx context.Context, cache remote.Cache, workloadID int64, now time.Time) error {
	return UpdateImport(ctx, cache, workloadID, map[string]any{"state": "succeeded", "error": ""}, now)
}

// RecordImportFailure records the end of an import job.
func RecordImportFailure(ctx context.Context, cache remote.Cache, workloadID int64, message string, now time.Time) error {
	return UpdateImport(ctx, cache, workloadID, map[string]any{"state": "failed", "error": Redact(message)}, now)
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func intValue(value *string) int64 {
	if value == nil {
		return 0
	}
	number, _ := strconv.ParseInt(strings.TrimSpace(*value), 10, 64)
	return number
}

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
