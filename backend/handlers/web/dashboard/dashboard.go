// Package dashboard has the dashboard and the pages about all resources of the team: backups, deployments, metrics, security,
// traffic, usage and vulnerabilities.
package dashboard

import (
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/canvasview"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/serverstate"
	"app/internal/teamresources"
	"app/internal/webauth"
	"app/internal/webshell"
)

const dashboardItems = 8

// status is LoadDashboard::serverStatus(): the label and the type of the badge.
func (s *fleetServer) status(env *serverstate.Env) (label, kind string) {
	switch {
	case s.Settings.ForceDisabled:
		return "Disabled", "error"
	case !s.Settings.Reachable && !s.Settings.Usable:
		return "Unavailable", "error"
	case !s.Settings.Reachable:
		return "Unreachable", "error"
	case !s.Settings.Usable:
		return "Not ready", "warning"
	case env.ProxySet(s.Server) && (s.Proxy.Get("status") != "running" || s.outdatedTraefik), s.SentinelEnabled() && s.sentinelLost(env.Now()):
		return "Attention required", "warning"
	}
	return "Operational", "success"
}

// sentinelLost is sentinelStatus() === 'out_of_sync'.
func (s *fleetServer) sentinelLost(now time.Time) bool {
	if s.SentinelWaiting.Valid {
		first := time.Duration(max(30, s.SentinelPushInterval+30)) * time.Second
		return !s.SentinelWaiting.Time.After(now.Add(-first))
	}
	return !s.SentinelLive(now)
}

func serverRows(c *webauth.Context, servers []*fleetServer) (rows []inertia.Props, orders inertia.Props, err error) {
	env, err := environmentOf(c)
	if err != nil {
		return nil, nil, err
	}
	rows, statuses := []inertia.Props{}, map[int64]string{}
	for _, s := range servers {
		label, kind := s.status(env)
		statuses[s.ID] = label
		var metrics any
		if s.metrics {
			metrics = c.Path("server.dashboard-metrics", "uuid", s.UUID)
		}
		rows = append(rows, inertia.P("uuid", s.UUID, "name", s.Name, "description", s.description, "href", c.Path("server.show", "server_uuid", s.UUID),
			"status", label, "statusType", kind, "metricsUrl", metrics))
	}
	byName := slices.Clone(servers)
	slices.SortStableFunc(byName, func(a, b *fleetServer) int { return application.CompareNatural(a.Name, b.Name) })
	for _, column := range []struct {
		name  string
		value func(*fleetServer) string
	}{{"name", func(s *fleetServer) string { return s.Name }}, {"description", func(s *fleetServer) string { return phpvalue.OrEmpty(s.description) }},
		{"status", func(s *fleetServer) string { return statuses[s.ID] }}} {
		for i, direction := range []string{"asc", "desc"} {
			sorted, uuids := slices.Clone(byName), []string{}
			slices.SortStableFunc(sorted, func(a, b *fleetServer) int {
				return application.CompareNatural(column.value(a), column.value(b)) * (1 - 2*i)
			})
			for _, s := range sorted[:min(dashboardItems, len(sorted))] {
				uuids = append(uuids, s.UUID)
			}
			orders = append(orders, inertia.Prop{Name: column.name + "-" + direction, Value: uuids})
		}
	}
	return rows, orders, nil
}

// starredCards is LoadDashboard::starredResources().
func starredCards(c *webauth.Context, checks *dashboardChecks, servers []*fleetServer) ([]inertia.Props, error) {
	resources, err := checks.resources()
	if err != nil {
		return nil, err
	}
	type star struct {
		id, of int64
		model  string
	}
	var stars []star
	if err := webshell.Rows(c, `SELECT id,starrable_type,starrable_id FROM stars WHERE user_id=$1 ORDER BY position,id`, func(rows *sql.Rows) error {
		var s star
		err := rows.Scan(&s.id, &s.model, &s.of)
		stars = append(stars, s)
		return err
	}, c.User.ID); err != nil {
		return nil, err
	}
	keys, chosen := teamresources.ByKey(resources), []*teamresources.Resource{}
	for _, s := range stars {
		if r := keys[teamresources.Key(s.model, s.of)]; r != nil {
			chosen = append(chosen, r)
		}
	}
	images, err := teamresources.Logos(c, chosen)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, s := range stars {
		if s.model == `App\Models\Server` {
			// Only a user with team-wide access has servers here.
			if i := slices.IndexFunc(servers, func(server *fleetServer) bool { return server.ID == s.of }); i >= 0 {
				out = append(out, inertia.P("starId", s.id, "name", servers[i].Name, "context", "Server", "href", c.RouteURL("server.show", "server_uuid", servers[i].UUID),
					"isServer", true, "logo", nil, "icon", "servers"))
			}
			continue
		}
		if r := keys[teamresources.Key(s.model, s.of)]; r != nil {
			out = append(out, inertia.P("starId", s.id, "name", r.Name, "context", r.Context(), "href", c.RouteURL(r.Page("configuration"), r.Params()...),
				"isServer", false, "logo", images[r.Key()], "icon", r.Icon()))
		}
	}
	return out, nil
}

// pendingInvitations is LoadDashboard::pendingInvitations().
func pendingInvitations(c *webauth.Context) ([]inertia.Props, error) {
	out := []inertia.Props{}
	return out, webshell.Rows(c, `SELECT i.uuid,t.name,i.role,i.created_at FROM team_invitations i JOIN teams t ON t.id=i.team_id JOIN users u ON u.id=$1
 WHERE i.email=lower(u.email) AND NOT COALESCE(u.created_by_invitation,false) AND u.email_verified_at IS NOT NULL AND NOT EXISTS(SELECT 1 FROM team_user m WHERE m.team_id=i.team_id AND m.user_id=u.id)
 ORDER BY i.created_at,i.id`, func(rows *sql.Rows) error {
		var uuid, team, role string
		var created sql.NullTime
		if err := rows.Scan(&uuid, &team, &role, &created); err != nil {
			return err
		}
		if c.App.Now().Sub(created.Time) <= 3*24*time.Hour {
			out = append(out, inertia.P("uuid", uuid, "teamName", team, "role", strings.ToUpper(role[:min(1, len(role))])+role[min(1, len(role)):],
				"url", c.Path("team.invitation.show", "uuid", uuid)))
		}
		return nil
	}, c.User.ID)
}

// latestDeployments are the active and the recent deployments of the applications that the user can see.
func latestDeployments(c *webauth.Context, access *webauth.Access) (any, error) {
	projects, environments, resources := access.Scope()
	list := func(condition, order string) ([]inertia.Props, error) {
		now, out := c.App.Now(), []inertia.Props{}
		return out, webshell.Rows(c, `SELECT q.deployment_uuid,q.deployment_url,q.application_name,q.pull_request_id,q.server_name,q.status,q.scan_gate_result,q.created_at,q.finished_at,
 CASE WHEN a.deleted_at IS NULL THEN p.name ELSE '' END,CASE WHEN a.deleted_at IS NULL THEN e.name ELSE '' END
 FROM applications a JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id
 JOIN LATERAL (SELECT * FROM application_deployment_queues d WHERE d.application_id=a.id::text AND `+condition+` ORDER BY d.id DESC LIMIT 5) q ON true
 WHERE p.team_id=$1 AND ($2 OR p.uuid=ANY($3) OR e.uuid=ANY($4) OR a.uuid=ANY($5)) ORDER BY `+order+` LIMIT 5`, func(rows *sql.Rows) error {
			var uuid, status, project, environment string
			var link, application, host *string
			var request int64
			var gate []byte
			var created, finished sql.NullTime
			if err := rows.Scan(&uuid, &link, &application, &request, &host, &status, &gate, &created, &finished, &project, &environment); err != nil {
				return err
			}
			label, kind := deploymentStatus(status, gate)
			out = append(out, inertia.P("uuid", uuid, "url", link, "applicationName", application, "pullRequestId", nonZero(request),
				"environmentPath", parents(" / ", project, environment), "serverName", host, "status", label, "statusType", kind, "spinning", status == "in_progress",
				"createdAt", isoTime(created), "createdAtTitle", dayDateTime(created), "createdAtHuman", phptime.AgoOrNil(created, now),
				"finishedAt", isoTime(finished), "finishedAtTitle", dayDateTime(finished), "finishedAtHuman", phptime.AgoOrNil(finished, now)))
			return nil
		}, c.Team.ID, access.WholeTeam(), projects, environments, resources)
	}
	active, err := list(`d.status IN ('in_progress','queued')`, "q.status,q.id")
	if err != nil {
		return nil, err
	}
	recent, err := list(`d.status NOT IN ('in_progress','queued')`, "q.id DESC")
	return inertia.P("active", active, "recent", recent), err
}

// isoTime is toIso8601String().
func isoTime(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time.UTC().Format("2006-01-02T15:04:05-07:00")
}

func Show(c *webauth.Context) (*webauth.Response, error) {
	checks := newChecks(c)
	access, err := checks.access()
	if err != nil {
		return nil, err
	}
	if access.WholeTeam() && canvasview.Opens(c, "dashboard") {
		return c.Redirect(c.Path("dashboard.canvas")), nil
	}
	if failure := c.Session.String("error"); apiwrite.Bool(failure) {
		webshell.FlashToast(c, webshell.Toast("error", failure))
	}
	var servers []*fleetServer
	hasKeys := false
	if access.WholeTeam() {
		if servers, err = checks.servers(); err != nil {
			return nil, err
		}
		if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM private_keys WHERE team_id=$1)`, c.Team.ID).Scan(&hasKeys); err != nil {
			return nil, err
		}
	}
	rows, orders, err := serverRows(c, servers)
	if err != nil {
		return nil, err
	}
	canCreate, err := places.WritesTeam(c)
	if err != nil {
		return nil, err
	}
	tabs, err := checks.tabs()
	if err != nil {
		return nil, err
	}
	urgent, err := checks.urgent(dashboardItems)
	if err != nil {
		return nil, err
	}
	invitations, err := pendingInvitations(c)
	if err != nil {
		return nil, err
	}
	starred, err := starredCards(c, checks, servers)
	if err != nil {
		return nil, err
	}
	return c.Render("Dashboard/Index", inertia.P("title", "Dashboard | Coolify", "dashboardTabs", tabs, "attention", urgent, "invitations", invitations,
		"starred", starred, "showsTeamSections", access.WholeTeam(), "canCreate", canCreate, "canCreatePrivateKey", c.Team.Admin(), "servers", rows,
		"serverOrders", orders, "serverViewMode", canvasview.ShownView(c, "dashboard_servers", "table"), "hasPrivateKeys", hasKeys,
		"hasTrafficAnalytics", slices.ContainsFunc(servers, func(s *fleetServer) bool { return s.traffic }), "itemLimit", dashboardItems,
		"deployments", inertia.Lazy(func() (any, error) { return latestDeployments(c, access) }),
		"urls", inertia.P("projects", c.Path("project.index"), "servers", c.Path("server.index"), "canvas", c.Path("dashboard.canvas"),
			"createServer", c.Path("server.create"), "privateKeys", c.Path("security.private-key.index"), "analytics", c.Path("analytics"),
			"traffic", c.Path("dashboard.traffic"), "unstar", c.Path("dashboard.stars.destroy", "star", "__star__"),
			"reorderStars", c.Path("dashboard.stars.reorder"), "saveServerView", c.Path("shell.list-view", "page", "dashboard_servers"))))
}

func DestroyStar(c *webauth.Context) (*webauth.Response, error) {
	id, err := strconv.ParseInt(c.Params["star"], 10, 64)
	if err != nil {
		return nil, webauth.NotFound
	}
	if _, err := c.App.DB.ExecContext(c, `DELETE FROM stars WHERE id=$1 AND user_id=$2`, id, c.User.ID); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("ok", true))
}

// ReorderStars saves the order of the starred cards. Stars of other teams keep their positions.
func ReorderStars(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("starIds", "present", "array", "max:1000"), apiwrite.F("starIds.*", "integer")); errs.Any() {
		return nil, webauth.Translated(apiwrite.Invalid(errs))
	}
	list, _ := in.Get("starIds").([]any)
	if object, ok := in.Get("starIds").(*apiwrite.Map); ok {
		for _, key := range object.Keys() {
			list = append(list, object.Get(key))
		}
	}
	now := c.App.Now().UTC().Format(time.DateTime)
	for position, id := range list {
		if _, err := c.App.DB.ExecContext(c, `UPDATE stars SET position=$1,updated_at=$2 WHERE id=$3 AND user_id=$4 AND position<>$1`,
			position, now, apiwrite.Int(id), c.User.ID); err != nil {
			return nil, err
		}
	}
	return c.JSON(http.StatusOK, inertia.P("ok", true))
}

func Canvas(c *webauth.Context) (*webauth.Response, error) {
	canvasview.Remember(c, "dashboard")
	tabs, err := newChecks(c).tabs()
	if err != nil {
		return nil, err
	}
	return c.Render("Canvas/Dashboard", inertia.P("title", "Dashboard > Canvas | Coolify", "dashboardTabs", tabs,
		"canvas", canvasview.Dataset(c, c.Team.ID, "endpoint", "/dashboard/canvas", "poll", "5"), "listUrl", c.RouteURL("dashboard")))
}
