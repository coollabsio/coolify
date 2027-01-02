package servers

import (
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/servers"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// flashFailure shows an error as a toast on the page that follows. ok is false when the error is not one for the user.
func flashFailure(c *webauth.Context, err error) (ok bool) {
	text, ok := webaction.Escaped(err)
	if ok {
		webshell.FlashToast(c, webshell.HtmlToast("error", text))
	}
	return ok
}

type toast struct {
	kind, title, html string // an empty title is the standard one of the kind
}

func toastRows(list []toast) [][]any {
	rows := [][]any{}
	for _, t := range list {
		rows = append(rows, []any{t.kind, phpvalue.OrNil(t.title), t.html})
	}
	return rows
}

// toasts answers JSON with the toasts of an action, after props.
func toasts(c *webauth.Context, props inertia.Props, list ...toast) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, props.With("toasts", toastRows(list)))
}

// Change runs fn with the locked rows of the server in one transaction.
func (s *Server) Change(c *webauth.Context, fn func(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting) error) error {
	return c.Write(func(u *apiwrite.Unit) error {
		server, err := models.Load[models.Server](u.Ctx, "id=$1", s.ID)
		if err != nil {
			return err
		}
		if server == nil {
			return webauth.Missing("Server")
		}
		settings, err := models.SettingsOf(u.Ctx, s.ID)
		if err != nil {
			return err
		}
		return fn(u, server, settings)
	})
}

// saveValidation stores the state and the result of a validation. logs is HTML of this package or of
// serversetup.CleanLogs, or nil.
func (s *Server) saveValidation(c *webauth.Context, logs any, more ...any) error {
	return s.Change(c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
		if err := models.Update(u.Ctx, server, apiwrite.M(more...)); err != nil {
			return err
		}
		_, err := u.Tx.ExecContext(u.Ctx, `UPDATE servers SET validation_logs=$2,updated_at=$3 WHERE id=$1`, s.ID, logs, u.Now().UTC().Format(time.DateTime))
		return err
	})
}

// AuditContext is the server part of an audit entry.
func AuditContext(server *models.Server, more ...any) *apiwrite.Map {
	return apiwrite.M(append([]any{"team_id", server.TeamID, "server_uuid", server.UUID, "server_name", server.Name}, more...)...)
}

// ChangeSettings saves the values and returns the names of the changed columns.
func ChangeSettings(u *apiwrite.Unit, settings *models.ServerSetting, values *apiwrite.Map) ([]string, error) {
	record, err := models.Record(u.Ctx, settings)
	if err != nil {
		return nil, err
	}
	if err := record.Fill(values); err != nil {
		return nil, err
	}
	changed := record.ChangedFields()
	return changed, u.Save(record)
}

// SaveSettings is ChangeSettings that audits the names of the columns.
func SaveSettings(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting, event string, values *apiwrite.Map) error {
	changed, err := ChangeSettings(u, settings, values)
	if err != nil || len(changed) == 0 {
		return err
	}
	return u.Audit(event, AuditContext(server, "changed_fields", changed))
}

// throttleValidation is Server::throttleValidation(). Its error has the text of the exception.
func (s *Server) throttleValidation(c *webauth.Context) error {
	return c.Write(func(u *apiwrite.Unit) error {
		refused, err := servers.ThrottleValidation(u, s.TeamID, s.IP)
		if err != nil || refused == nil {
			return err
		}
		body, _ := refused.Body.(*apiwrite.Map)
		return webauth.Refusal(apiwrite.String(body.Get("message")))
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

// dependencies are the parts of the request that code of the queue workers needs.
func dependencies(c *webauth.Context) *live.Deps {
	service := c.Acting()
	queue, _ := service.Queue.(*handoff.Queue)
	return &live.Deps{DB: c.App.DB, Redis: c.App.Redis, CachePrefix: c.App.CachePrefix, Queue: queue, Remote: service.Remote, HTTP: service.HTTP,
		Write: service, Key: c.App.Crypt, Now: webaction.UTCNow(c), Instance: live.Instance{Version: c.App.Version, Cloud: service.Cloud, Root: config.Get().Paths.Root}}
}
