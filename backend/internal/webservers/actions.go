package webservers

import (
	"cmp"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"time"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/compose/yaml"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/jobs/misc"
	jobs "app/internal/jobs/servers"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/sentinelmetrics"
	"app/internal/servers"
	"app/internal/serversetup"
	"app/internal/serverstate"
	"app/internal/servertransfer"
	"app/internal/webauth"
	"app/internal/webcredentials"
)

// Refusal is an exception of PHP code with a text for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// refusedHTML is a Refusal whose text is HTML already.
type refusedHTML string

func (r refusedHTML) Error() string { return string(r) }

// invalidForm is a ValidationException that an action turns into a toast.
type invalidForm struct{ *apiwrite.Errors }

func (e invalidForm) Error() string { return e.Summary() }

// first maps each field to its first message.
func (e invalidForm) first() inertia.Props {
	out := inertia.Props{}
	for _, field := range e.Fields() {
		out = append(out, inertia.Prop{Name: field, Value: e.FirstOf(field)})
	}
	return out
}

// validate checks in and gives an invalidForm.
func validate(in apiwrite.Input, messages apiwrite.Messages, rules ...apiwrite.FieldRules) error {
	if errs := in.Validate(messages, rules...); errs.Any() {
		return invalidForm{errs}
	}
	return nil
}

// Message is $e->getMessage() of the exceptions that PHP shows to the user. ok is false for any other error: that is a
// defect or a lost connection, which gives a 500 and goes to the log.
func Message(err error) (text string, ok bool) {
	var (
		refusal  Refusal
		markup   refusedHTML
		form     invalidForm
		command  *remote.Error
		abort    *webauth.Abort
		proxied  proxy.Refusal
		ports    *proxy.ConfigurationError
		name     *proxy.InvalidContainerName
		badYAML  *yaml.ParseError
		rejected *apiwrite.ValidationError
		unsaved  *webauth.Invalid
		runners  misc.RunnerProblem
		sentinel sentinelmetrics.Refusal
		created  webcredentials.Refusal
		install  serversetup.Refusal
		transfer servertransfer.Problem
		step     jobs.StepProblem
		limited  *cloudprovider.RateLimitError
		hosted   *cloudprovider.APIError
		coded    *cloudprovider.CodeError
		lost     *outbound.ConnectionError
	)
	switch {
	case errors.As(err, &command):
		return command.Message, true
	case errors.As(err, &abort):
		if abort.Status == http.StatusForbidden && abort.Message == "" {
			return "This action is unauthorized.", true
		}
		return abort.Message, abort.Status < 500
	case errors.As(err, &rejected):
		return rejected.Message, true
	case errors.As(err, &unsaved):
		return unsaved.Summary(), true
	case errors.As(err, &refusal), errors.As(err, &markup), errors.As(err, &form), errors.As(err, &proxied), errors.As(err, &ports), errors.As(err, &name), errors.As(err, &badYAML),
		errors.As(err, &sentinel), errors.As(err, &created), errors.As(err, &install), errors.As(err, &transfer), errors.As(err, &step), errors.As(err, &runners), errors.As(err, &limited), errors.As(err, &hosted), errors.As(err, &coded):
		return err.Error(), true
	case errors.As(err, &lost):
		return lost.Message, true
	}
	return "", false
}

// failed answers an error that PHP does not catch, or an action on the server of a development instance.
func failed(err error) (*webauth.Response, error) {
	if errors.Is(err, live.ErrRunInPHP) {
		return webauth.Unported("development only"), nil
	}
	return nil, err
}

// Escaped is the message for a toast, which shows HTML.
func Escaped(err error) (string, bool) {
	var markup refusedHTML
	if errors.As(err, &markup) {
		return string(markup), true
	}
	text, ok := Message(err)
	return serversetup.EscapeHTML(text), ok
}

// flashFailure shows an error as a toast on the page that follows. ok is false when the error is not one for the user.
func flashFailure(c *webauth.Context, err error) (ok bool) {
	text, ok := Escaped(err)
	if ok {
		Toast(c, "error", text)
	}
	return ok
}

type toast struct {
	kind, title, html string // an empty title is the standard one of the kind
}

func toastRows(list []toast) [][]any {
	rows := [][]any{}
	for _, t := range list {
		rows = append(rows, []any{t.kind, optional(t.title), t.html})
	}
	return rows
}

// toasts answers JSON with the toasts of an action, after props.
func toasts(c *webauth.Context, props inertia.Props, list ...toast) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, props.With("toasts", toastRows(list)))
}

// Change runs fn with the records of the server in one transaction.
func (s *Server) Change(c *webauth.Context, fn func(u *apiwrite.Unit, server, settings *apiwrite.Record) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		server, err := u.Load("server", "id=$1 AND deleted_at IS NULL", s.ID)
		if err != nil {
			return err
		}
		if server == nil {
			return webauth.Missing("Server")
		}
		if err := defaultProxy(server); err != nil {
			return err
		}
		settings, err := u.ServerSettings(s.ID)
		if err != nil {
			return err
		}
		return fn(u, server, settings)
	})
}

// defaultProxy is the retrieved event of the Server model: the first save of a new server also writes this default.
func defaultProxy(server *apiwrite.Record) error {
	attributes := apiwrite.ServerProxy(server)
	if attributes.Get("redirect_enabled") != nil {
		return nil
	}
	attributes.Set("redirect_enabled", true)
	return server.Set("proxy", attributes)
}

// saveValidation stores the state and the result of a validation. logs is HTML of this package or of
// serversetup.CleanLogs, or nil.
func (s *Server) saveValidation(c *webauth.Context, logs any, more ...any) error {
	return s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		if err := server.Fill(apiwrite.M(more...)); err != nil {
			return err
		}
		if err := u.Save(server); err != nil {
			return err
		}
		_, err := u.Tx.ExecContext(u.Ctx, `UPDATE servers SET validation_logs=$2,updated_at=$3 WHERE id=$1`, s.ID, logs, u.Now().UTC().Format(time.DateTime))
		return err
	})
}

// AuditContext is the server part of an audit entry.
func AuditContext(server *apiwrite.Record, more ...any) *apiwrite.Map {
	return apiwrite.M(append([]any{"team_id", server.Raw("team_id"), "server_uuid", server.UUID(), "server_name", server.Get("name")}, more...)...)
}

// saveSettings saves changed settings and audits the names of the columns. It returns them.
func saveSettings(u *apiwrite.Unit, server, settings *apiwrite.Record, event string) ([]string, error) {
	changed := settings.ChangedFields()
	if err := u.Save(settings); err != nil || len(changed) == 0 {
		return changed, err
	}
	return changed, u.Audit(event, AuditContext(server, "changed_fields", changed))
}

// Environment gives the shared server code the connections of the request. Do not use it inside a transaction.
func Environment(c *webauth.Context) (*serverstate.Env, error) {
	service := c.Acting()
	cache, err := service.Cache()
	if err != nil {
		return nil, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return nil, errors.New("webservers: no Redis cache")
	}
	return &serverstate.Env{DB: c.App.DB, Cache: redis, Remote: service.Remote, Queue: service.Queue, Write: service, Now: utcNow(c), Cloud: service.Cloud,
		Version: c.App.Version, Root: cmp.Or(os.Getenv("COOLIFY_ROOT"), ".."), Storage: remote.ConfigFromEnv().StorageDir}, nil
}

// throttleValidation is Server::throttleValidation(). Its error has the text of the exception.
func (s *Server) throttleValidation(c *webauth.Context) error {
	return c.Write(func(u *apiwrite.Unit) error {
		refused, err := servers.ThrottleValidation(u, s.TeamID, s.IP)
		if err != nil || refused == nil {
			return err
		}
		body, _ := refused.Body.(*apiwrite.Map)
		return Refusal(apiwrite.String(body.Get("message")))
	})
}

// reload reads the server again after a change.
func (s *Server) reload(c *webauth.Context) (*Server, error) { return Load(c, c.App.DB, s.ID) }

func modelArgs(server int64) handoff.Args {
	return handoff.Args{"server": handoff.Model("Server", server)}
}

// scalar is the input value of a form field: anything but a text, a number or a boolean is null.
func scalar(in apiwrite.Input, name string) any {
	switch value := in.Get(name).(type) {
	case []any, *apiwrite.Map:
		return nil
	default:
		return value
	}
}

func isMissing(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// dependencies are the parts of the request that code of the queue workers needs.
func dependencies(c *webauth.Context) *live.Deps {
	service := c.Acting()
	queue, _ := service.Queue.(*handoff.Queue)
	return &live.Deps{DB: c.App.DB, Redis: c.App.Redis, CachePrefix: c.App.CachePrefix, Queue: queue, Remote: service.Remote, HTTP: service.HTTP,
		Write: service, Key: c.App.Crypt, Now: utcNow(c), Instance: live.Instance{Version: c.App.Version, Cloud: service.Cloud, Root: cmp.Or(os.Getenv("COOLIFY_ROOT"), "..")}}
}

// utcNow is the clock with the time zone of the texts that Laravel writes.
func utcNow(c *webauth.Context) func() time.Time {
	return func() time.Time { return c.App.Now().UTC() }
}
