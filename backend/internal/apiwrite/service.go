// Package apiwrite ports the parts of Laravel that every write route needs:
// request parsing, validation, Eloquent writes with audit events, access rules
// and side effects after the commit. README.md shows how to add an area.
package apiwrite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"math/big"
	"net/http"
	"os/exec"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"app/internal/access"
	"app/internal/database"
	"app/internal/handoff"
	"app/internal/outbound"
	"app/internal/remote"
	"go.laravel.com/crypt"
)

// Dispatcher starts a background job after the commit. *handoff.Queue is one.
type Dispatcher interface {
	Push(ctx context.Context, job handoff.Job) error
}

// Service holds what all write routes share.
type Service struct {
	DB      *sql.DB // The read-only pool of the API. Handlers use the transaction.
	Effects *access.Effects
	Crypt   *crypt.Encrypter
	Queue   Dispatcher
	Remote  *remote.Runner   // SSH. Load a server with remote.LoadServer.
	HTTP    *outbound.Client // Git providers, webhooks and S3.
	Cloud   bool
	Clock   func() time.Time
	// Debug logs the error behind a 500. It can contain request values.
	Debug bool
	actor *actor // Of the request that InTx works for. See Call.Acting.
}

// Unit is one transaction with its side effects. Live jobs use it through InTx.
type Unit struct {
	Ctx context.Context
	Tx  Tx
	*Service
	actor  *actor
	guest  *actor // The client of a request without a user.
	cache  map[string]bool
	after  []func(context.Context) error
	outer  *Unit // The unit whose context this one started with.
	audits *auditOrder
}

// Call is one write request.
type Call struct {
	*Unit
	R      *http.Request
	P      access.Principal
	w      http.ResponseWriter
	body   []byte
	memory callMemory
}

// Response is a reply after a commit. Fail makes the same reply as an error,
// which rolls back.
type Response struct {
	Status int
	Body   any
	Header http.Header
}

// JSON is response()->json($body, $status).
func JSON(status int, body any) (*Response, error) { return &Response{Status: status, Body: body}, nil }

// Message is response()->json(['message' => $text], $status).
func Message(status int, text string) (*Response, error) { return JSON(status, M("message", text)) }

type failure struct {
	Response
	denied string
}

func (f *failure) Error() string { return http.StatusText(f.Status) }

// Fail replies without keeping any write of the request.
func Fail(status int, body any) error {
	return &failure{Response: Response{Status: status, Body: body}}
}

// FailMessage is Fail with a message.
func FailMessage(status int, text string) error { return Fail(status, M("message", text)) }

// NotFound is a 404 with "<label> not found.".
func NotFound(label string) error { return FailMessage(http.StatusNotFound, label+" not found.") }

// Invalid is the 422 of most API controllers.
func Invalid(errs *Errors) error {
	return Fail(http.StatusUnprocessableEntity, M("message", "Validation failed.", "errors", errs))
}

// InvalidField is Invalid with one message.
func InvalidField(field, message string) error {
	errs := NewErrors()
	errs.Add(field, message)
	return Invalid(errs)
}

// Denied is a policy denial: a 403 and the audit event api.auth.policy_denied.
// An empty message gives the Laravel default.
func Denied(message string) error {
	if message == "" {
		message = "This action is unauthorized."
	}
	shown := StripTags(strings.ReplaceAll(message, "<br/>", " "))
	if shown == "" || shown == "This action is unauthorized." {
		shown = "You are not authorized to perform this action."
	}
	return &failure{Response{Status: http.StatusForbidden, Body: M("message", shown, "error", "Unauthorized")}, message}
}

var errOutcomeUnknown = FailMessage(http.StatusServiceUnavailable, "Update outcome unknown. Read the resource before retrying.")

// Handler runs in one transaction. A returned error rolls back: use Fail and the
// other error replies, or any error for a 500. A returned Response commits, also
// with a 4xx status, because PHP keeps the rows that it wrote before the reply.
type Handler func(c *Call) (*Response, error)

// Handle runs h for one authenticated request. It never repeats a transaction.
func (s *Service) Handle(h Handler) func(http.ResponseWriter, *http.Request, access.Principal) {
	return func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		c := &Call{Unit: s.unit(r.Context()), R: r, P: p, w: w}
		c.actor = &actor{R: r, P: p}
		s.reply(w, r, &p, c, h)
	}
}

func (s *Service) reply(w http.ResponseWriter, r *http.Request, p *access.Principal, c *Call, h Handler) {
	defer c.memory.reservation.Release()
	result, err := c.run(h)
	var failed *failure
	if errors.As(err, &failed) {
		result = &failed.Response
		if failed.denied != "" {
			s.Effects.AuditPolicyDeniedReason(r, s.DB, s.Cloud, p, failed.denied)
		}
	} else if large, ok := errors.AsType[*outbound.TooLarge](err); ok {
		s.report(r, err)
		result = &Response{Status: http.StatusBadGateway, Body: M("message", large.Message)}
	} else if err != nil {
		s.report(r, err)
		result = &Response{Status: http.StatusInternalServerError, Body: M("message", "Server Error")}
	}
	respond(w, result)
}

func (s *Service) report(r *http.Request, err error) {
	switch {
	case s.Debug:
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	case database.Code(err) != "":
		log.Printf("%s failed: SQLSTATE %s", route(r), database.Code(err))
	default:
		log.Printf("%s failed: %s", route(r), safeReason(err))
	}
}

// route is the method and the pattern of a request, without the values of its path.
func route(r *http.Request) string {
	if strings.Contains(r.Pattern, " ") {
		return r.Pattern
	}
	return r.Method + " " + r.Pattern
}

// safeReason is the text of an error of the system, and only the type of another error, because its text can have a secret.
func safeReason(err error) string {
	if failed, ok := errors.AsType[*exec.Error](err); ok {
		return failed.Error()
	}
	if failed, ok := errors.AsType[*fs.PathError](err); ok {
		return failed.Error()
	}
	if failed, ok := errors.AsType[syscall.Errno](err); ok {
		return failed.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded.Error()
	}
	for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(err) {
		err = next
	}
	return fmt.Sprintf("%T", err)
}

func respond(w http.ResponseWriter, result *Response) {
	for name, values := range result.Header {
		w.Header()[name] = values
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	if text, ok := result.Body.(HTML); ok {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(result.Status)
		io.WriteString(w, string(text))
		return
	}
	body, err := Encode(result.Body)
	if err != nil {
		result.Status, body = http.StatusInternalServerError, []byte(`{"message":"Server Error"}`)
	}
	w.WriteHeader(result.Status)
	w.Write(body)
}

func (s *Service) unit(ctx context.Context) *Unit {
	u := &Unit{Service: s, actor: s.actor, cache: map[string]bool{}}
	u.outer, _ = ctx.Value(unitKey{}).(*Unit)
	u.Ctx = context.WithValue(database.WithUnit(s.Context(ctx)), unitKey{}, u)
	return u
}

// Context lets the queries of app/models use ctx. The context of a unit does that already.
func (s *Service) Context(ctx context.Context) context.Context {
	if s == nil || s.DB == nil {
		return ctx
	}
	return WithReads(ctx, s.DB)
}

func (c *Call) run(h Handler) (result *Response, err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("panic: %v\n%s", value, debug.Stack())
		}
		if c.Tx != nil {
			c.Tx.Rollback()
		}
	}()
	if err = c.begin(); err != nil {
		return result, err
	}
	if result, err = h(c); c.memory.err != nil {
		return nil, c.memory.err
	} else if err != nil {
		return result, err
	}
	return result, c.commit()
}

func (u *Unit) begin() error {
	tx, err := u.Effects.Writer.BeginTx(u.Ctx, nil)
	if err != nil {
		return err
	}
	u.Tx = tx
	return nil
}

func (u *Unit) commit() error {
	err := u.Tx.Commit()
	u.Tx = nil
	if err == nil && u.outer != nil && database.Writing(u.outer.Ctx) {
		// The rows are saved with the outer unit, so the side effects wait for it too.
		u.outer.after = append(u.outer.after, u.after...)
		maps.Copy(u.outer.cache, u.cache)
		u.after = nil
		clear(u.cache)
		return nil
	}
	// The client can disconnect, but the change is saved.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(u.Ctx), 5*time.Second)
	defer cancel()
	// A lost commit acknowledgement can still mean that the rows changed.
	for key := range u.cache {
		if u.Effects.Redis.Del(ctx, u.Effects.Prefix+key).Err() != nil {
			log.Print("cannot clear a cache entry after a write")
		}
	}
	clear(u.cache)
	if err != nil {
		return errOutcomeUnknown
	}
	after := u.after
	u.after = nil
	// The rows are saved, so each side effect runs, also after one that failed or was slow.
	for _, fn := range after {
		if failed := sideEffect(ctx, fn); failed != nil {
			log.Print("a side effect failed after a write")
			err = errOutcomeUnknown
		}
	}
	return err
}

func sideEffect(ctx context.Context, fn func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return fn(ctx)
}

// Commit saves the rows written so far, runs their side effects and starts the
// next transaction. Call it before slow work such as SSH commands, and where
// PHP keeps rows although a later step fails.
func (u *Unit) Commit() error {
	if err := u.commit(); err != nil {
		return err
	}
	return u.begin()
}

// InTx runs fn in one transaction without a request user, for live jobs. Model
// writes then have no audit event, as in Auditable. Call.Acting keeps the user.
func (s *Service) InTx(ctx context.Context, fn func(u *Unit) error) error {
	u := s.unit(ctx)
	if err := u.begin(); err != nil {
		return err
	}
	defer func() {
		if u.Tx != nil {
			u.Tx.Rollback()
		}
	}()
	if err := fn(u); err != nil {
		return err
	}
	return u.commit()
}

// Now is now(). Never use time.Now or the SQL now() for a stored time: the
// harness compares times exactly.
func (u *Unit) Now() time.Time {
	if u.Clock != nil {
		return u.Clock().UTC()
	}
	return time.Now().UTC()
}

// AfterCommit runs fn after the rows are saved. The request replies 503 when fn fails.
func (u *Unit) AfterCommit(fn func(ctx context.Context) error) { u.after = append(u.after, fn) }

// Dispatch starts a PHP job, action or broadcast event after the commit.
func (u *Unit) Dispatch(job handoff.Job) {
	u.AfterCommit(func(ctx context.Context) error {
		if u.Queue == nil {
			return errors.New("no queue")
		}
		return u.Queue.Push(ctx, job)
	})
}

// Savepoint runs fn so that a failed statement does not stop the transaction,
// for createOrFirst() and caught query exceptions.
func (u *Unit) Savepoint(fn func() error) error {
	if _, err := u.Tx.ExecContext(u.Ctx, "SAVEPOINT apiwrite"); err != nil {
		return err
	}
	err := fn()
	end := "RELEASE SAVEPOINT apiwrite"
	if err != nil {
		end = "ROLLBACK TO SAVEPOINT apiwrite"
	}
	if _, failed := u.Tx.ExecContext(u.Ctx, end); failed != nil {
		return failed
	}
	return err
}

// IsUniqueViolation reports a duplicate key error.
func IsUniqueViolation(err error) bool {
	return database.Code(err) == "23505"
}

// Exists is $query->exists(): c.Exists("tags WHERE team_id=$1 AND name=$2", ...).
func (u *Unit) Exists(from string, args ...any) (found bool, err error) {
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT EXISTS(SELECT 1 FROM "+from+")", args...).Scan(&found)
	return found, err
}

// Param is a route parameter.
func (c *Call) Param(name string) string { return c.R.PathValue(name) }

// NewPublicID is new_public_id(): 24 random base62 characters in lower case.
func NewPublicID() (string, error) {
	const letters = "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyz0123456789"
	limit := big.NewInt(int64(len(letters)))
	var id [24]byte
	for i := range id {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		id[i] = letters[n.Int64()]
	}
	return string(id[:]), nil
}

// MarshalJSON writes the messages by attribute.
func (e *Errors) MarshalJSON() ([]byte, error) { return Encode(e.fields) }

var _ json.Marshaler = (*Errors)(nil)
