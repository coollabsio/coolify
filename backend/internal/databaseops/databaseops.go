// Package databaseops holds the checks that every start, restart and import of a
// standalone database shares. It ports App\Support\DatabaseOperationReservation
// and the parts of ResourceStartActivity and StartDatabase that the API needs.
package databaseops

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/remote"
)

// Messages of PHP.
const (
	InProgress = "Another start, restart or import of this database is already in progress."
	Expired    = "The queued start or restart waited too long in the queue and was not run. Start the database again."

	interruptedMessage     = "Interrupted by a Coolify restart."
	staleMessage           = "Marked as failed: no progress was recorded for too long."
	importStoppedMessage   = "The import was stopped. The database may be partly restored."
	importUnstoppedMessage = "The database may be partly restored."
)

// Operations of activity_log.
const (
	Start  = "database-start"
	Import = "database_import"
)

const (
	reservationTTL  = 600 * time.Second
	queuedStale     = 600 * time.Second
	inProgressStale = 900 * time.Second
	importStale     = 7200 * time.Second
	importMargin    = 1800 * time.Second
)

func key(uuid string) string { return "database-operation-pending:" + uuid }

// UUID is Str::uuid().
func UUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Acquire reserves a database for one operation. The token is empty when
// another operation holds the reservation.
func Acquire(ctx context.Context, cache remote.Cache, uuid string) (string, error) {
	token := UUID()
	ok, err := cache.Add(ctx, key(uuid), token, reservationTTL)
	if err != nil || !ok {
		return "", err
	}
	return token, nil
}

// Renew reports whether the token still holds the reservation, and extends it.
func Renew(ctx context.Context, cache remote.Cache, uuid, token string) (bool, error) {
	holder, found, err := cache.Get(ctx, key(uuid))
	if err != nil || !found || holder != token {
		return false, err
	}
	return true, cache.Put(ctx, key(uuid), token, reservationTTL)
}

// Release drops the reservation only while the token holds it.
func Release(ctx context.Context, cache remote.Cache, uuid, token string) error {
	holder, found, err := cache.Get(ctx, key(uuid))
	if err != nil || !found || holder != token {
		return err
	}
	return cache.Forget(ctx, key(uuid))
}

// Busy is StartDatabase::operationInProgressError() !== null. token is the
// reservation of the caller, which does not count. It marks stale activities as
// failed.
func Busy(u *apiwrite.Unit, uuid, token string) (bool, error) {
	cache, err := u.Cache()
	if err != nil {
		return false, err
	}
	holder, held, err := cache.Get(u.Ctx, key(uuid))
	if err != nil {
		return false, err
	}
	if held && holder != token {
		return true, nil
	}
	live := false
	for _, operation := range []string{Start, Import} {
		found, err := failStale(u, `properties->>'operation'=$2`, uuid, operation)
		if err != nil {
			return false, err
		}
		live = live || found
	}
	if live {
		return true, nil
	}
	latest, err := list(u, `true ORDER BY created_at DESC LIMIT 1`, uuid)
	if err != nil || len(latest) == 0 {
		return false, err
	}
	return latest[0].active() && !latest[0].stale(u), nil
}

// Reserve is StartDatabase::reserveOperation(). The token is empty when another
// operation is in progress.
func Reserve(u *apiwrite.Unit, uuid string) (string, error) {
	cache, err := u.Cache()
	if err != nil {
		return "", err
	}
	token, err := Acquire(u.Ctx, cache, uuid)
	if err != nil || token == "" {
		return "", err
	}
	busy, err := Busy(u, uuid, token)
	if err != nil || busy {
		return "", errors.Join(err, Release(context.WithoutCancel(u.Ctx), cache, uuid, token))
	}
	return token, nil
}

// DispatchReserved is StartDatabase::dispatchReserved(): it starts the action
// after the commit, and releases the reservation when that fails.
func DispatchReserved(u *apiwrite.Unit, class string, database *apiwrite.Record, token string) {
	job := handoff.Job{Class: class, Args: handoff.Args{
		"database": handoff.Model(strings.TrimPrefix(database.Model.Class, `App\Models\`), database.ID()), "reservation": token,
	}}
	uuid := database.UUID()
	u.AfterCommit(func(ctx context.Context) error {
		err := u.Queue.Push(ctx, job)
		if err != nil {
			if cache, failed := u.Cache(); failed == nil {
				_ = Release(ctx, cache, uuid, token)
			}
		}
		return err
	})
}

type activity struct {
	id                   int64
	description          string
	properties           *apiwrite.Map
	createdAt, updatedAt *time.Time
}

func list(u *apiwrite.Unit, where string, args ...any) ([]*activity, error) {
	return activities(u, "properties->>'type_uuid'=$1 AND "+where, args...)
}

func activities(u *apiwrite.Unit, where string, args ...any) ([]*activity, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT id,COALESCE(description,''),COALESCE(properties::text,'{}'),created_at,updated_at
 FROM activity_log WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*activity
	for rows.Next() {
		a := &activity{}
		var properties string
		if err := rows.Scan(&a.id, &a.description, &properties, &a.createdAt, &a.updatedAt); err != nil {
			return nil, err
		}
		value, err := apiwrite.Decode([]byte(properties))
		if err != nil {
			return nil, err
		}
		if a.properties, _ = value.(*apiwrite.Map); a.properties == nil {
			a.properties = apiwrite.M()
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (a *activity) text(property string) string { return apiwrite.String(a.properties.Get(property)) }

func (a *activity) active() bool {
	return slices.Contains([]string{"queued", "in_progress"}, a.text("status"))
}

func (a *activity) stale(u *apiwrite.Unit) bool {
	at := a.updatedAt
	if at == nil {
		at = a.createdAt
	}
	if at == nil {
		return true
	}
	limit := inProgressStale
	switch {
	case a.text("operation") == Import:
		limit = max(importStale, time.Duration(remote.ConfigFromEnv().CommandTimeout)*time.Second+importMargin)
	case a.text("status") == "queued":
		limit = queuedStale
	}
	return !at.After(u.Now().Add(-limit))
}

// Str::isUuid().
var isUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var cleanupKeys = []string{"container", "containerTmpPath", "scriptPath", "serverId", "operationUuid", "containerName",
	"serverTmpPath", "credentialTmpPath", "uploadTeamId", "uploadId"}

// cleanup is DatabaseImportCleanup::stored(). It is nil without usable data.
func (a *activity) cleanup() handoff.Args {
	stored, _ := a.properties.Get("cleanup").(*apiwrite.Map)
	if stored == nil {
		return nil
	}
	out := handoff.Args{}
	for _, key := range cleanupKeys {
		switch value := stored.Get(key).(type) {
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

// FailInterrupted is ResourceStartActivity::failInterrupted(): a restart of Coolify ended the starts and imports that did
// not finish. It runs before any queue worker starts.
func FailInterrupted(u *apiwrite.Unit) (int, error) {
	interrupted, err := activities(u, `properties->>'status' IN ('queued','in_progress') AND (properties->>'operation' IN ($1,$2)
 OR EXISTS(SELECT 1 FROM services s WHERE s.uuid=properties->>'type_uuid' AND s.deleted_at IS NULL)) ORDER BY id`, Start, Import)
	for _, a := range interrupted {
		if err := a.fail(u, interruptedMessage); err != nil {
			return 0, err
		}
	}
	return len(interrupted), err
}

// fail is ResourceStartActivity::fail(). For an import it also queues the stop of the restore that can still run.
func (a *activity) fail(u *apiwrite.Unit, reason string) error {
	if a.text("operation") != Import {
		return a.markFailed(u, reason)
	}
	cleanup := a.cleanup()
	if cleanup == nil {
		return a.markFailed(u, reason+" "+importUnstoppedMessage)
	}
	a.properties.Set("stop_requested_at", iso8601(u.Now()))
	if err := a.markFailed(u, reason+" "+importStoppedMessage); err != nil {
		return err
	}
	cleanup["stopRestore"] = true
	u.Dispatch(handoff.Job{Class: `App\Events\DatabaseImportFinished`, Args: handoff.Args{"data": cleanup}})
	return nil
}

// FinishStop is DatabaseImportCleanup::finishStop(): the imports of an operation that wait for the stop of their failed task fail now.
func FinishStop(u *apiwrite.Unit, operation string) error {
	waiting, err := activities(u, `properties->>'operation_uuid'=$1 AND properties->>'operation'=$2 AND properties->>'status' IN ('queued','in_progress')`, operation, Import)
	if err != nil {
		return err
	}
	for _, a := range waiting {
		if reason := a.text("stop_reason"); !apiwrite.Blank(a.properties.Get("stop_reason")) {
			if err := a.markFailed(u, reason+" "+importStoppedMessage); err != nil {
				return err
			}
		}
	}
	return nil
}

func iso8601(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05-07:00") }

func (a *activity) markFailed(u *apiwrite.Unit, message string) error {
	a.properties.Set("status", "error")
	a.properties.Set("error", message)
	a.properties.Set("failed_at", iso8601(u.Now()))
	if a.properties.Get("exitCode") == nil {
		a.properties.Set("exitCode", int64(1))
	}
	entries := []any{}
	if value, err := apiwrite.Decode([]byte(a.description)); err == nil {
		if stored, ok := value.([]any); ok {
			entries = stored
		}
	}
	var order int64
	for _, entry := range entries {
		if entry, ok := entry.(*apiwrite.Map); ok {
			order = max(order, apiwrite.Int(entry.Get("order")))
		}
	}
	entries = append(entries, apiwrite.M("type", "stderr", "output", "\n"+message+"\n", "timestamp", time.Now().UnixNano(), "batch", int64(1), "order", order+1))
	description, err := apiwrite.Encode(entries)
	if err != nil {
		return err
	}
	properties, err := apiwrite.Encode(a.properties)
	if err != nil {
		return err
	}
	_, err = u.Tx.ExecContext(u.Ctx, "UPDATE activity_log SET properties=$1,description=$2,updated_at=$3 WHERE id=$4",
		string(properties), string(description), u.Now().Format("2006-01-02 15:04:05"), a.id)
	return err
}
