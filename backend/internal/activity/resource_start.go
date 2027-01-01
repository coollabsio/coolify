package activity

import (
	"context"
	"database/sql"
	"time"

	"app/internal/apiwrite"
	"app/internal/phptime"
	"app/internal/remote"
)

// startOperation is ResourceStartActivity::DATABASE_START_OPERATION.
const startOperation = "database-start"

// StartRun is the activity of one database start.
type StartRun struct {
	row     *row
	service *apiwrite.Service
	now     func() time.Time
}

// LogStart stores the queued activity of a database start. In a request, the user is its causer.
func LogStart(ctx context.Context, s *apiwrite.Service, now func() time.Time, class string, id int64, uuid string, server *remote.Server) (*StartRun, error) {
	r := &row{properties: apiwrite.M("server_uuid", server.UUID, "type", Inline, "type_uuid", uuid, "status", Queued,
		"team_id", server.TeamID, "operation", startOperation)}
	raw, err := apiwrite.Encode(r.properties)
	if err != nil {
		return nil, err
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		var causer, causerType any
		if user := u.Principal(); user != nil {
			causer, causerType = user.UserID, `App\Models\User`
		}
		return u.Tx.QueryRowContext(ctx, `INSERT INTO activity_log (log_name,description,subject_type,subject_id,causer_type,causer_id,properties,event,created_at,updated_at)
 VALUES ('default','[]',$1,$2,$3,$4,$5,$6,$7,$7) RETURNING id`, class, id, causerType, causer, string(raw), Inline, now().UTC().Format(time.DateTime)).Scan(&r.id)
	})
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
func (r *StartRun) MarkFailed(ctx context.Context, message string) error {
	message = remote.Redact(message, nil, nil)
	r.row.merge("status", Failed, "error", message, "failed_at", phptime.ISO(r.now()))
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
 AND properties->>'operation'=$2 AND properties->>'status' IN ($3,$4,$5) AND id>$6)`, uuid, startOperation, Queued, InProgress, Finished, r.row.id).Scan(&newer)
	return newer, err
}

// LatestStart gives the id of the latest start activity of a database, or 0.
func LatestStart(ctx context.Context, s *apiwrite.Service, uuid string) (int64, error) {
	var id sql.NullInt64
	err := s.Effects.Writer.QueryRowContext(ctx, `SELECT max(id) FROM activity_log WHERE properties->>'type_uuid'=$1 AND properties->>'operation'=$2`, uuid, startOperation).Scan(&id)
	return id.Int64, err
}
