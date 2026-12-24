// Package webtraffic gives the props of the traffic analytics pages. It ports LoadTrafficAnalytics and
// TrafficAnalyticsProps.
package webtraffic

import (
	"cmp"
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"slices"
	"strings"

	"app/internal/apimetrics"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/sentineltraffic"
	"app/internal/serverstate"
	"app/internal/webauth"
)

// Ranges are the windows of the pages.
var Ranges = []string{"24h", "7d", "30d"}

// Range is the window that the query names, or 24h.
func Range(c *webauth.Context) string {
	if value := c.Input.String("range"); slices.Contains(Ranges, value) {
		return value
	}
	return "24h"
}

// Server is a server of the current team.
type Server struct {
	*serverstate.Server
	Collects bool // is_traffic_analytics_enabled
	ipMode   string
}

// Servers are the servers of the current team by name.
func Servers(c *webauth.Context) ([]*Server, error) {
	var ids []int64
	out := []*Server{}
	err := scan(c, `SELECT s.id,COALESCE(t.is_traffic_analytics_enabled,false),COALESCE(t.traffic_ip_mode,'full')
 FROM servers s JOIN server_settings t ON t.server_id=s.id WHERE s.team_id=$1 AND s.deleted_at IS NULL ORDER BY s.name`, func(rows *sql.Rows) error {
		var id int64
		s := &Server{}
		err := rows.Scan(&id, &s.Collects, &s.ipMode)
		ids, out = append(ids, id), append(out, s)
		return err
	}, c.Team.ID)
	if err != nil {
		return nil, err
	}
	for i, id := range ids {
		if out[i].Server, err = serverstate.Load(c, c.App.DB, id); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Collecting are the servers with traffic analytics.
func Collecting(servers []*Server) (out []*Server) {
	for _, s := range servers {
		if s.Collects {
			out = append(out, s)
		}
	}
	return out
}

func scan(c *webauth.Context, query string, each func(*sql.Rows) error, args ...any) error {
	rows, err := c.App.DB.QueryContext(c, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := each(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func hash(text string) string {
	sum := md5.Sum([]byte(text))
	return hex.EncodeToString(sum[:])
}

func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// State is AnalyticsController::state(): the props for the filters of the query. scoped is the UUID of the server of
// a server page, or empty.
func State(c *webauth.Context, env *serverstate.Env, scoped string) (inertia.Props, error) {
	span := Range(c)
	all, err := Servers(c)
	if err != nil {
		return nil, err
	}
	servers, chosen, chart, nudge := Collecting(all), c.Input.String("server"), "global-analytics", any(nil)
	options := []inertia.Props{}
	if scoped != "" {
		i := slices.IndexFunc(all, func(s *Server) bool { return s.UUID == scoped })
		if i < 0 {
			return nil, webauth.Missing("Server")
		}
		servers, chosen, chart = Collecting(all[i:i+1]), scoped, "server-analytics-"+scoped
		options = append(options, inertia.P("value", scoped, "label", all[i].Name))
	} else {
		for _, s := range servers {
			options = append(options, inertia.P("value", s.UUID, "label", s.Name))
		}
		if !slices.ContainsFunc(servers, func(s *Server) bool { return s.UUID == chosen }) {
			chosen = ""
		}
		nudge = nudgeOf(c, all)
	}

	team, err := resourcesOf(c)
	if err != nil {
		return nil, err
	}
	groups, known := team.options(servers, chosen)
	app := c.Input.String("app")
	if !known[app] {
		app = ""
	}

	targets := servers
	switch {
	case scoped != "":
	case app != "":
		targets = slices.DeleteFunc(slices.Clone(servers), func(s *Server) bool { return s.UUID != team.byUUID[app].server })
	case chosen != "":
		targets = slices.DeleteFunc(slices.Clone(servers), func(s *Server) bool { return s.UUID != chosen })
	}
	data, err := load(c, env, team, targets, app, span)
	if err != nil {
		return nil, err
	}
	return inertia.P("chartId", chart, "range", span, "serverUuid", chosen, "appUuid", app, "hasServers", len(servers) > 0,
		"serverOptions", options, "appOptions", groups, "nudge", nudge, "serverIndexUrl", c.Path("server.index"), "data", data), nil
}

// nudgeOf names the servers that can turn on traffic analytics.
func nudgeOf(c *webauth.Context, all []*Server) any {
	var eligible []*Server
	var uuids []string
	for _, s := range all {
		if !s.Collects && !s.IsSwarm() && !s.IsBuild() {
			eligible, uuids = append(eligible, s), append(uuids, s.UUID)
		}
	}
	if eligible == nil {
		return nil
	}
	slices.SortStableFunc(uuids, phpvalue.Compare)
	name, url := any(nil), c.Path("server.index")
	if len(eligible) == 1 {
		name, url = phpvalue.Limit(eligible[0].Name, 16), c.Path("server.analytics", "server_uuid", eligible[0].UUID)
	}
	return inertia.P("key", hash(strings.Join(uuids, ","))[:12], "count", len(eligible), "name", name, "url", url)
}

// mergedMode is TrafficIpMode::forServers().
func mergedMode(servers []*Server) string {
	modes := map[string]bool{}
	for _, s := range servers {
		modes[s.ipMode] = true
	}
	delete(modes, "off")
	switch {
	case len(servers) > 0 && len(modes) == 0:
		return "off"
	case len(modes) == 1 && modes["anonymized"]:
		return "anonymized"
	}
	return "full"
}

// volume is a row of the lists of applications and hosts.
type volume struct {
	key             string
	owner           *resource // nil for a key that no resource of the team owns
	requests, bytes int64
}

type volumes struct {
	rows  []*volume
	byKey map[string]*volume
}

func (v *volumes) add(key string, owner *resource, requests, bytes int64) {
	row := v.byKey[key]
	if row == nil {
		if v.byKey == nil {
			v.byKey = map[string]*volume{}
		}
		row = &volume{key: key, owner: owner}
		v.byKey[key], v.rows = row, append(v.rows, row)
	}
	row.requests += requests
	row.bytes += bytes
}

func (v *volumes) top() []*volume {
	slices.SortStableFunc(v.rows, func(a, b *volume) int { return cmp.Compare(b.requests, a.requests) })
	return v.rows[:min(50, len(v.rows))]
}

// load is LoadTrafficAnalytics::handle(). A server that does not answer is left out.
func load(c *webauth.Context, env *serverstate.Env, team *resources, targets []*Server, app, span string) (any, error) {
	mode := mergedMode(targets)
	clients := make([]*sentineltraffic.Client, len(targets))
	for i, s := range targets {
		clients[i] = &sentineltraffic.Client{Env: env, Server: s.Server, UUID: app, Range: span, Sensitive: true, IPMode: mode}
	}
	if app == "" {
		if err := sentineltraffic.Prefetch(c, clients); err != nil {
			return nil, err
		}
	}
	var captures []apimetrics.Capture
	var apps, hosts volumes
	attributed := false
	for _, client := range clients {
		if app != "" {
			found, err := client.Collect(c)
			if c.Err() != nil {
				return nil, c.Err()
			}
			if err == nil {
				captures = append(captures, found...)
			}
			continue
		}
		capture, leaders, err := client.ServerWide(c, !attributed)
		if err != nil {
			return nil, err
		}
		if capture == nil {
			continue
		}
		captures = append(captures, *capture)
		attributed = attributed || capture.Attribution != nil
		for _, leader := range leaders {
			owner, host, err := team.lookup(c, leader.Key)
			if err != nil {
				return nil, err
			}
			key := leader.Key
			if owner != nil {
				key = owner.uuid
			}
			apps.add(key, owner, leader.Requests, leader.Bytes)
			hosts.add(host, nil, leader.Requests, leader.Bytes)
		}
	}
	if captures == nil {
		return nil, nil
	}
	for i := range captures {
		if err := complete(c, team, &captures[i]); err != nil {
			return nil, err
		}
	}
	return props(c, apimetrics.Format(span, true, captures), mode, span, apps.top(), hosts.top()), nil
}

// OfResource is LoadResourceTrafficAnalytics with TrafficAnalyticsProps: the traffic of one application or service. mode is
// traffic_ip_mode of the server.
func OfResource(c *webauth.Context, env *serverstate.Env, server *serverstate.Server, mode string, team int64, uuid, span string) (inertia.Props, error) {
	captures, err := (&sentineltraffic.Client{Env: env, Server: server, UUID: uuid, Range: span, Sensitive: true, IPMode: mode}).Collect(c)
	if err != nil {
		return nil, err
	}
	owner, err := resourcesIn(c, team, uuid)
	if err != nil {
		return nil, err
	}
	primary := ""
	if known := owner.byUUID[uuid]; known != nil {
		primary = known.primary()
	}
	for i := range captures {
		if err := complete(c, owner, &captures[i]); err != nil {
			return nil, err
		}
		for _, row := range captures[i].Paths {
			// Any other key has the first domain of the resource.
			if row.App != "" && row.Path != others && captures[i].Domains[row.App] == "" && primary != "" {
				captures[i].Domains[row.App] = primary
			}
		}
	}
	return props(c, apimetrics.Format(span, true, captures), mode, span, nil, nil), nil
}

// complete adds the domains of the paths, and drops coordinates that are not on the globe.
func complete(ctx context.Context, team *resources, capture *apimetrics.Capture) error {
	capture.Domains = map[string]string{}
	for _, row := range capture.Paths {
		if row.App == "" || row.Path == "__other__" {
			continue
		}
		_, host, err := team.lookup(ctx, row.App)
		if err != nil {
			return err
		}
		if host != "" {
			capture.Domains[row.App] = host
		}
	}
	cities := capture.Breakdowns["city"]
	for i, row := range cities {
		if row.Lat == nil || row.Lon == nil || max(*row.Lat, -*row.Lat) > 90 || max(*row.Lon, -*row.Lon) > 180 {
			cities[i].Lat, cities[i].Lon = nil, nil
		}
	}
	return nil
}
