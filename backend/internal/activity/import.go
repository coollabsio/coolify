package activity

import (
	"context"
	"errors"
	"regexp"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
)

// The stop of a database import: App\Support\DatabaseImport\DatabaseImportCleanup.
const (
	importOperation       = "database_import"
	stopRequestedProperty = "stop_requested_at"
	stopReasonProperty    = "stop_reason"
)

// The local ssh command ends with these codes when the restore did not report its own result.
var transportFailures = map[int]string{
	124: "The import timed out.",
	255: "The connection to the server was lost.",
}

var cleanupKeys = []string{"container", "containerTmpPath", "scriptPath", "serverId", "operationUuid", "containerName",
	"serverTmpPath", "credentialTmpPath", "uploadTeamId", "uploadId"}

// Str::isUuid().
var isUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// storedCleanup returns nil when the activity has no usable cleanup data.
func (r *row) storedCleanup() handoff.Args {
	data, _ := r.properties.Get("cleanup").(*apiwrite.Map)
	out := handoff.Args{}
	for _, key := range cleanupKeys {
		switch value := data.Get(key).(type) {
		case string, int64:
			out[key] = value
		}
	}
	_, server := out["serverId"].(int64)
	operation, _ := out["operationUuid"].(string)
	if !server || !isUUID.MatchString(operation) {
		return nil
	}
	return out
}

// stopImport is stopAfterTaskFailure(): it queues the stop of a restore that can still run in the
// database container. The activity stays in progress until the stop has run. It returns false when
// the caller must mark the activity as failed itself.
func (r *row) stopImport(ctx context.Context, s *apiwrite.Service, now time.Time, reason string) (bool, error) {
	if r.text("operation") != importOperation {
		return false, nil
	}
	current, err := load(ctx, s, r.id)
	if errors.Is(err, ErrMissing) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if status := current.text("status"); status != Queued && status != InProgress {
		return false, nil
	}
	if current.stopRequested() {
		return true, nil
	}
	cleanup := current.storedCleanup()
	if cleanup == nil {
		return false, nil
	}
	// Save the flag first, so the listener and a retried task see it.
	current.merge(stopRequestedProperty, iso8601(now), stopReasonProperty, reason)
	if err := current.save(ctx, s, now, "properties"); err != nil {
		return false, err
	}
	r.properties = current.properties
	cleanup["stopRestore"] = true
	dispatchEvent(ctx, s, "DatabaseImportFinished", cleanup)
	return true, nil
}

func iso8601(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05-07:00") }
