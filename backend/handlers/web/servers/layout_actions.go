package servers

import (
	"net/http"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/proxy"
	"app/internal/webaction"
	"app/internal/webauth"
)

// LayoutStar is ServerLayoutController::star().
func LayoutStar(c *webauth.Context) (*webauth.Response, error) {
	s, err := FindOwn(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	starred := false
	err = c.Write(func(u *apiwrite.Unit) error {
		result, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM stars WHERE user_id=$1 AND starrable_type=$2 AND starrable_id=$3`, c.User.ID, webaction.ServerClass, s.ID)
		if err != nil {
			return err
		}
		if removed, err := result.RowsAffected(); err != nil || removed > 0 {
			return err
		}
		starred = true
		_, err = u.Tx.ExecContext(u.Ctx, `INSERT INTO stars(user_id,starrable_type,starrable_id,position,created_at,updated_at)
 VALUES($1,$2,$3,(SELECT COALESCE(max(position),-1)+1 FROM stars WHERE user_id=$1),$4,$4)`, c.User.ID, webaction.ServerClass, s.ID, u.Now().Format("2006-01-02 15:04:05"))
		return err
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("starred", starred))
}

// proxyAction finds the server and checks manageProxy.
func proxyAction(fn func(*webauth.Context, *Server) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		s, err := FindOwn(c, c.Params["uuid"])
		if err == nil {
			err = s.Authorize(c)
		}
		if err != nil {
			return nil, err
		}
		return fn(c, s)
	}
}

func layoutFailure(c *webauth.Context, err error) (*webauth.Response, error) {
	text, ok := webaction.Message(err)
	if !ok {
		return nil, err
	}
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", text))
}

// LayoutProxyStart is ServerLayoutController::startProxy().
var LayoutProxyStart = proxyAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	var started any
	err := s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		p, err := proxy.Open(u, server)
		if err != nil {
			return err
		}
		if _, err := p.ShouldStart(true); err != nil {
			return err
		}
		if err := p.Start(true, false); err != nil {
			return err
		}
		if p.Activity != 0 {
			started = p.Activity
		}
		return u.Audit("ui.proxy.started", AuditContext(server))
	})
	if err != nil {
		return layoutFailure(c, err)
	}
	return c.JSON(http.StatusOK, inertia.P("activityId", started))
})

// queueProxy starts a job and answers before it runs.
func queueProxy(event string, job func(server int64) handoff.Job, more ...any) webauth.Handler {
	return proxyAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
		err := s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
			u.Dispatch(job(s.ID))
			return u.Audit(event, AuditContext(server, more...))
		})
		if err != nil {
			return layoutFailure(c, err)
		}
		return c.JSON(http.StatusOK, inertia.P("ok", true))
	})
}

// LayoutProxyRestart and LayoutProxyStop are ServerLayoutController::restartProxy() and stopProxy().
var (
	LayoutProxyRestart = queueProxy("ui.proxy.restarted", func(server int64) handoff.Job {
		return handoff.Job{Class: `App\Jobs\RestartProxyJob`, Args: modelArgs(server)}
	})
	LayoutProxyStop = queueProxy("ui.proxy.stopped", func(server int64) handoff.Job {
		args := modelArgs(server)
		args["forceStop"] = true
		return handoff.Job{Class: `App\Actions\Proxy\StopProxy`, Args: args}
	}, "force", true)
)

// LayoutProxyCheck is ServerLayoutController::checkProxy().
var LayoutProxyCheck = proxyAction(func(c *webauth.Context, s *Server) (*webauth.Response, error) {
	var problem any
	err := s.Change(c, func(u *apiwrite.Unit, server, _ *apiwrite.Record) error {
		p, err := proxy.Open(u, server)
		if err == nil {
			_, err = p.ShouldStart(true)
		}
		return err
	})
	if err != nil {
		text, ok := webaction.Message(err)
		if !ok {
			return nil, err
		}
		problem = text
	}
	if s, err = s.reload(c); err != nil {
		return nil, err
	}
	status, err := Status(c, s)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, status.With("error", problem))
})

// LayoutActivity is ServerLayoutController::activity(). The activity can belong to any resource that the user can change.
func LayoutActivity(c *webauth.Context) (*webauth.Response, error) {
	if _, err := FindOwn(c, c.Params["uuid"]); err != nil {
		return nil, err
	}
	output, exit, failure, err := webaction.Activity(c, c.Params["activity"])
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("output", output, "exitCode", exit, "error", failure))
}
