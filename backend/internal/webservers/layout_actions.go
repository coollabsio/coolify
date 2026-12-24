package webservers

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/proxy"
	"app/internal/webauth"
	"app/internal/webplace"
)

// LayoutStar is ServerLayoutController::star().
func LayoutStar(c *webauth.Context) (*webauth.Response, error) {
	s, err := FindOwn(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	starred := false
	err = c.Write(func(u *apiwrite.Unit) error {
		result, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM stars WHERE user_id=$1 AND starrable_type=$2 AND starrable_id=$3`, c.User.ID, MorphClass, s.ID)
		if err != nil {
			return err
		}
		if removed, err := result.RowsAffected(); err != nil || removed > 0 {
			return err
		}
		starred = true
		_, err = u.Tx.ExecContext(u.Ctx, `INSERT INTO stars(user_id,starrable_type,starrable_id,position,created_at,updated_at)
 VALUES($1,$2,$3,(SELECT COALESCE(max(position),-1)+1 FROM stars WHERE user_id=$1),$4,$4)`, c.User.ID, MorphClass, s.ID, u.Now().Format("2006-01-02 15:04:05"))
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
	text, ok := Message(err)
	if !ok {
		return failed(err)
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
		text, ok := Message(err)
		if !ok {
			return failed(err)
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
	output, exit, err := Activity(c, c.Params["activity"])
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("output", output, "exitCode", exit))
}

// Activity reads the output of a remote command for a user who can change its resource or server. Any other user gets 404.
func Activity(c *webauth.Context, id string) (output string, exitCode any, err error) {
	number, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return "", nil, webauth.NotFound
	}
	var description, kind *string
	var subject *int64
	var raw []byte
	err = c.App.DB.QueryRowContext(c, `SELECT description,subject_type,subject_id,COALESCE(properties,'{}') FROM activity_log WHERE id=$1`, number).Scan(&description, &kind, &subject, &raw)
	if isMissing(err) {
		return "", nil, webauth.NotFound
	}
	if err != nil {
		return "", nil, err
	}
	decoded, err := apiwrite.Decode(raw)
	if err != nil {
		return "", nil, err
	}
	properties, _ := decoded.(*apiwrite.Map)
	if properties == nil {
		properties = apiwrite.M()
	}
	allowed, err := canReadActivity(c, kind, subject, properties)
	if err != nil {
		return "", nil, err
	}
	if !allowed {
		return "", nil, webauth.NotFound
	}
	if description != nil {
		output = activityOutput(*description)
	}
	return output, properties.Get("exitCode"), nil
}

// canReadActivity is AuthorizeActivityRead.
func canReadActivity(c *webauth.Context, kind *string, subject *int64, properties *apiwrite.Map) (allowed bool, err error) {
	if kind != nil && subject != nil {
		found, allowed, err := canUpdateSubject(c, *kind, *subject)
		if err != nil || found {
			return allowed, err
		}
	}
	// The uuid of a deleted record can belong to another team later, so the team of the activity must match.
	team, err := strconv.ParseInt(apiwrite.String(properties.Get("team_id")), 10, 64)
	if err != nil {
		return false, nil
	}
	if uuid := apiwrite.String(properties.Get("type_uuid")); uuid != "" {
		var id, owner int64
		err := c.App.DB.QueryRowContext(c, `SELECT s.id,p.team_id FROM services s JOIN environments e ON e.id=s.environment_id JOIN projects p ON p.id=e.project_id
 WHERE s.uuid=$1 AND s.deleted_at IS NULL ORDER BY s.id LIMIT 1`, uuid).Scan(&id, &owner)
		if err != nil && !isMissing(err) {
			return false, err
		}
		if err == nil && owner == team {
			_, allowed, err := canUpdateSubject(c, `App\Models\Service`, id)
			return allowed, err
		}
	}
	if uuid := apiwrite.String(properties.Get("server_uuid")); uuid != "" {
		var owner int64
		err := c.App.DB.QueryRowContext(c, `SELECT team_id FROM servers WHERE uuid=$1 AND deleted_at IS NULL ORDER BY id LIMIT 1`, uuid).Scan(&owner)
		if isMissing(err) {
			return false, nil
		}
		member := c.User.TeamByID(owner)
		return err == nil && owner == team && member != nil && member.Admin(), err
	}
	return false, nil
}

// canUpdateSubject checks the update policy of the record that an activity belongs to.
func canUpdateSubject(c *webauth.Context, class string, id int64) (found, allowed bool, err error) {
	if class == MorphClass {
		var team int64
		err := c.App.DB.QueryRowContext(c, `SELECT team_id FROM servers WHERE id=$1 AND deleted_at IS NULL`, id).Scan(&team)
		if isMissing(err) {
			return false, false, nil
		}
		member := c.User.TeamByID(team)
		return err == nil, err == nil && member != nil && member.Admin(), err
	}
	kind := ""
	for _, name := range slices.Concat([]string{"application", "service"}, apiwrite.Databases) {
		if apiwrite.ModelOf(name).Class == class {
			kind = name
		}
	}
	if kind == "" {
		return false, false, nil
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		record, err := webplace.First(u, kind, "id", "id=$1", id)
		if err != nil || record == nil {
			return err
		}
		found = true
		name := "database"
		if kind == "application" || kind == "service" {
			name = kind
		}
		place, err := webplace.Of(c, u, name, record)
		if err != nil || place == nil {
			return err
		}
		allowed, err = place.Can("update")
		return err
	})
	return found, allowed, err
}

// activityOutput is RunRemoteProcess::decodeOutput().
func activityOutput(description string) string {
	var lines []struct {
		Order  json.Number
		Output string
	}
	if json.Unmarshal([]byte(description), &lines) != nil {
		return ""
	}
	order := func(n json.Number) float64 { f, _ := n.Float64(); return f }
	slices.SortStableFunc(lines, func(a, b struct {
		Order  json.Number
		Output string
	}) int {
		return cmp.Compare(order(a.Order), order(b.Order))
	})
	var out strings.Builder
	for _, line := range lines {
		out.WriteString(line.Output)
	}
	return out.String()
}
