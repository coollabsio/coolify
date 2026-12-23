package activity

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/remote"
)

// The operations of App\Support\ResourceStartActivity.
const (
	StartOperation  = "database-start"
	ImportOperation = importOperation
)

const (
	queuedStaleAfter     = 600 * time.Second
	inProgressStaleAfter = 900 * time.Second
	importStaleAfter     = 7200 * time.Second // Without a longer SSH timeout.
	importStaleMargin    = 1800 * time.Second
	staleMessage         = "Marked as failed: no progress was recorded for too long."
)

// StartRun is the activity of one database or service start, or of a database import.
type StartRun struct {
	row     *row
	service *apiwrite.Service
	now     func() time.Time
}

// LogStart stores the queued activity of a database start.
func LogStart(ctx context.Context, s *apiwrite.Service, now func() time.Time, class string, id int64, uuid string, server *remote.Server) (*StartRun, error) {
	r := &row{properties: apiwrite.M("server_uuid", server.UUID, "type", Inline, "type_uuid", uuid, "status", Queued,
		"team_id", server.TeamID, "operation", StartOperation)}
	raw, err := apiwrite.Encode(r.properties)
	if err != nil {
		return nil, err
	}
	err = s.Effects.Writer.QueryRowContext(ctx, `INSERT INTO activity_log (log_name,description,subject_type,subject_id,properties,event,created_at,updated_at)
 VALUES ('default','[]',$1,$2,$3,$4,$5,$5) RETURNING id`, class, id, string(raw), Inline, now().UTC().Format(time.DateTime)).Scan(&r.id)
	return &StartRun{r, s, now}, err
}

// FindStart reads an activity. It gives ErrMissing when the row is gone.
func FindStart(ctx context.Context, s *apiwrite.Service, now func() time.Time, id int64) (*StartRun, error) {
	r, err := load(ctx, s, id)
	if err != nil {
		return nil, err
	}
	return &StartRun{r, s, now}, nil
}

func (r *StartRun) ID() int64      { return r.row.id }
func (r *StartRun) Status() string { return r.row.text("status") }

// SetStatus stores the status with more properties, given as key and value.
func (r *StartRun) SetStatus(ctx context.Context, status string, more ...any) error {
	r.row.merge(append([]any{"status", status}, more...)...)
	return r.row.save(ctx, r.service, r.now(), "properties")
}

// Append stores one part of the output of the start. The caller redacts it.
func (r *StartRun) Append(ctx context.Context, stream, text string) error {
	r.append(stream, text, int64(len(r.row.description)+1))
	return r.row.save(ctx, r.service, r.now(), "description")
}

func (r *StartRun) append(stream, text string, order int64) {
	r.row.description = append(r.row.description, apiwrite.M("type", stream, "output", text,
		"timestamp", time.Now().UnixNano(), "batch", int64(1), "order", order))
}

// MarkFailed is ResourceStartActivity::markFailed(): it adds the redacted reason to the output.
func (r *StartRun) MarkFailed(ctx context.Context, message string, more ...any) error {
	message = remote.Redact(message, nil, nil)
	r.row.merge(more...)
	r.row.merge("status", Failed, "error", message, "failed_at", iso8601(r.now()))
	if r.row.properties.Get("exitCode") == nil {
		r.row.merge("exitCode", int64(1))
	}
	last := int64(0)
	for _, entry := range r.row.description {
		if entry, ok := entry.(*apiwrite.Map); ok {
			last = max(last, apiwrite.Int(entry.Get("order")))
		}
	}
	r.append("stderr", "\n"+message+"\n", last+1)
	return r.row.save(ctx, r.service, r.now(), "properties", "description")
}

// NewerStart tells if a later start of the same database is queued, running or finished.
func (r *StartRun) NewerStart(ctx context.Context, uuid string) (newer bool, err error) {
	err = r.service.Effects.Writer.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM activity_log WHERE properties->>'type_uuid'=$1
 AND properties->>'operation'=$2 AND properties->>'status' IN ($3,$4,$5) AND id>$6)`, uuid, StartOperation, Queued, InProgress, Finished, r.row.id).Scan(&newer)
	return newer, err
}

// LatestStart gives the id of the latest start activity of a database, or 0.
func LatestStart(ctx context.Context, s *apiwrite.Service, uuid string) (int64, error) {
	var id sql.NullInt64
	err := s.Effects.Writer.QueryRowContext(ctx, `SELECT max(id) FROM activity_log WHERE properties->>'type_uuid'=$1 AND properties->>'operation'=$2`, uuid, StartOperation).Scan(&id)
	return id.Int64, err
}

// InProgressOf tells if a start or an import of a database is queued or running. It first marks the stale ones as failed
// and stops a stale import, as ResourceStartActivity::failStale() and latestRunning().
func InProgressOf(ctx context.Context, s *apiwrite.Service, now func() time.Time, uuid string) (bool, error) {
	busy := false
	for _, operation := range []string{StartOperation, ImportOperation} {
		ids, err := active(ctx, s, uuid, operation)
		if err != nil {
			return false, err
		}
		for _, id := range ids {
			r, err := FindStart(ctx, s, now, id)
			if err != nil {
				return false, err
			}
			stale, err := r.stale(ctx)
			if err != nil {
				return false, err
			}
			if !stale {
				busy = true
			} else if err := r.failStale(ctx); err != nil {
				return false, err
			}
		}
	}
	if busy {
		return true, nil
	}
	var latest int64
	err := s.Effects.Writer.QueryRowContext(ctx, `SELECT id FROM activity_log WHERE properties->>'type_uuid'=$1 ORDER BY created_at DESC, id DESC LIMIT 1`, uuid).Scan(&latest)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	r, err := FindStart(ctx, s, now, latest)
	if err != nil || !slices.Contains([]string{Queued, InProgress}, r.Status()) {
		return false, err
	}
	stale, err := r.stale(ctx)
	return !stale, err
}

func active(ctx context.Context, s *apiwrite.Service, uuid, operation string) ([]int64, error) {
	rows, err := s.Effects.Writer.QueryContext(ctx, `SELECT id FROM activity_log WHERE properties->>'type_uuid'=$1 AND properties->>'operation'=$2
 AND properties->>'status' IN ($3,$4) ORDER BY id`, uuid, operation, Queued, InProgress)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *StartRun) stale(ctx context.Context) (bool, error) {
	var progress sql.NullTime
	err := r.service.Effects.Writer.QueryRowContext(ctx, `SELECT coalesce(updated_at, created_at) FROM activity_log WHERE id=$1`, r.row.id).Scan(&progress)
	if err != nil || !progress.Valid {
		return true, err
	}
	after := inProgressStaleAfter
	switch {
	case r.row.text("operation") == ImportOperation:
		after = max(importStaleAfter, time.Duration(remote.ConfigFromEnv().CommandTimeout)*time.Second+importStaleMargin)
	case r.Status() == Queued:
		after = queuedStaleAfter
	}
	return !progress.Time.After(r.now().Add(-after)), nil
}

func (r *StartRun) failStale(ctx context.Context) error {
	if r.row.text("operation") != ImportOperation {
		return r.MarkFailed(ctx, staleMessage)
	}
	cleanup := r.row.storedCleanup()
	if cleanup == nil {
		return r.MarkFailed(ctx, staleMessage+" The database may be partly restored.")
	}
	// Save the stop flag before the stop is queued, so a retried task sees it.
	if err := r.MarkFailed(ctx, staleMessage+" The import was stopped. The database may be partly restored.", stopRequestedProperty, iso8601(r.now())); err != nil {
		return err
	}
	cleanup["stopRestore"] = true
	dispatchEvent(ctx, r.service, "DatabaseImportFinished", cleanup)
	return nil
}
