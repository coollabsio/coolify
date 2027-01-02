// Package activity runs remote commands in the background with a row in
// activity_log that holds their command, output and status. It ports
// remote_process() and App\Actions\CoolifyTask\RunRemoteProcess.
package activity

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/sqltext"
)

// Class is the job that runs the command.
const Class = `App\Jobs\CoolifyTask`

// ActivityTypes of PHP.
const (
	Inline  = "inline"
	Command = "command"
)

// ProcessStatus of PHP.
const (
	Queued     = "queued"
	InProgress = "in_progress"
	Finished   = "finished"
	Failed     = "error"
)

// ErrMissing means that the activity row no longer exists.
var ErrMissing = errors.New("the activity no longer exists")

// Options are the optional arguments of remote_process().
type Options struct {
	Type         string // Inline by default.
	Untyped      bool   // An empty type. The job then fails, as in PHP.
	TypeUUID     string
	Subject      *apiwrite.Record // The resource that the activity belongs to.
	IgnoreErrors bool
	Event        string // Short name of the event that is dispatched at the end.
	EventData    any    // Without data, the event gets the team or the user.
	Properties   *apiwrite.Map
	Timeout      time.Duration // Replaces the job timeout of ten minutes.
	Queue        string        // "high" by default.
}

// Start is remote_process(). It stores the activity and starts the job after the
// commit. The caller checks that the actor may use the server.
func Start(u *apiwrite.Unit, server *remote.Server, commands []string, o Options) (int64, error) {
	if server.IsNonRoot() {
		commands = remote.SudoLines(commands, server.User)
	}
	var causer, causerType any
	if user := u.Principal(); user != nil {
		member, err := u.Exists("team_user WHERE user_id=$1 AND team_id IN (0,$2)", user.UserID, server.TeamID)
		if err != nil {
			return 0, err
		}
		if !member {
			return 0, errors.New("User is not part of the team that owns this server")
		}
		causer, causerType = user.UserID, `App\Models\User`
	}
	kind := o.Type
	if kind == "" && !o.Untyped {
		kind = Inline
	}
	properties := apiwrite.M()
	for _, key := range o.Properties.Keys() {
		properties.Set(key, o.Properties.Get(key))
	}
	var typeUUID any
	if o.TypeUUID != "" {
		typeUUID = o.TypeUUID
	}
	for _, pair := range [][2]any{
		{"server_uuid", server.UUID}, {"command", u.Crypt.EncryptString(strings.Join(commands, "\n"))}, {"command_encrypted", true},
		{"type", kind}, {"type_uuid", typeUUID}, {"status", Queued}, {"team_id", server.TeamID},
	} {
		properties.Set(pair[0].(string), pair[1])
	}
	raw, err := apiwrite.Encode(properties)
	if err != nil {
		return 0, err
	}
	var subject, subjectType any
	if o.Subject != nil {
		subject, subjectType = o.Subject.ID(), o.Subject.Model.Class
	}
	var id int64
	err = u.Tx.QueryRowContext(u.Ctx, `INSERT INTO activity_log
 (log_name,description,subject_type,subject_id,causer_type,causer_id,properties,event,created_at,updated_at)
 VALUES ('default','[]',$1,$2,$3,$4,$5,$6,$7,$7) RETURNING id`,
		subjectType, subject, causerType, causer, string(raw), kind, u.Now().Format(time.DateTime)).Scan(&id)
	if err != nil {
		return 0, err
	}
	args := handoff.Args{"activity": handoff.Model("Activity", id), "ignore_errors": o.IgnoreErrors, "call_event_on_finish": nil, "call_event_data": o.EventData}
	if o.Event != "" {
		args["call_event_on_finish"] = o.Event
	}
	if o.Timeout > 0 {
		args["timeout"] = int64(o.Timeout / time.Second)
	}
	if o.Queue != "" {
		args["queue"] = o.Queue
	}
	u.Dispatch(handoff.Job{Class: Class, Args: args})
	return id, nil
}

// row is one activity with the columns that a task reads and writes.
type row struct {
	id          int64
	description []any
	properties  *apiwrite.Map
	subjectType sql.NullString
	subjectID   sql.NullInt64
	causerID    sql.NullInt64
}

func load(ctx context.Context, s *apiwrite.Service, id int64) (*row, error) {
	r := &row{id: id}
	var description string
	var properties sql.NullString
	err := s.Effects.Writer.QueryRowContext(ctx, `SELECT description,properties::text,subject_type,subject_id,causer_id FROM activity_log WHERE id=$1`, id).
		Scan(&description, &properties, &r.subjectType, &r.subjectID, &r.causerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, err
	}
	if value, err := apiwrite.Decode([]byte(description)); err == nil {
		r.description, _ = value.([]any)
	}
	if value, err := apiwrite.Decode([]byte(properties.String)); err == nil {
		r.properties, _ = value.(*apiwrite.Map)
	}
	if r.properties == nil {
		r.properties = apiwrite.M()
	}
	return r, nil
}

func (r *row) merge(pairs ...any) {
	for i := 0; i < len(pairs); i += 2 {
		r.properties.Set(pairs[i].(string), pairs[i+1])
	}
}

func (r *row) text(key string) string { return apiwrite.String(r.properties.Get(key)) }

func (r *row) stopRequested() bool { return !apiwrite.Blank(r.properties.Get(stopRequestedProperty)) }

// command is RemoteProcessCommand::read().
func (r *row) command(s *apiwrite.Service) (string, error) {
	command, ok := r.properties.Get("command").(string)
	if !ok {
		return "", errors.New("The command of this task was already removed.")
	}
	if r.properties.Get("command_encrypted") != true {
		return command, nil
	}
	return cryptreader.String(s.Crypt, command)
}

func (r *row) save(ctx context.Context, s *apiwrite.Service, now time.Time, columns ...sqltext.SQL) error {
	query, args := sqltext.SQL("UPDATE activity_log SET updated_at=$1"), []any{now.UTC().Format(time.DateTime), r.id}
	for i, column := range columns {
		value := any(r.properties)
		if column == "description" {
			value = slices.Clone(r.description)
		}
		raw, err := apiwrite.Encode(value)
		if err != nil {
			return err
		}
		query += "," + column + "=" + sqltext.Param(3+i)
		args = append(args, string(raw))
	}
	_, err := s.Effects.Writer.ExecContext(ctx, query+" WHERE id=$2", args...)
	return err
}
