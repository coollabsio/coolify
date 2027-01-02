// Package metrics serves the metrics and traffic of the API, which Sentinel collects on the servers.
package metrics

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiwrite"
	"app/internal/sentinelmetrics"
	"app/internal/sentineltraffic"
	"app/internal/serverstate"
	"app/internal/sqltext"
)

// readLimit ends slow reads before the write timeout of the server, so the client gets the 502 answer.
const readLimit = 90 * time.Second

// target is what a request measures, with the settings of its server.
type target struct {
	class            string // The PHP class.
	id, server       int64
	metrics, traffic bool
	days             int
	ipMode           string
}

const settingsSQL = `SELECT s.id, ss.is_metrics_enabled, ss.is_traffic_analytics_enabled, ss.sentinel_metrics_history_days, COALESCE(ss.traffic_ip_mode,'')
FROM servers s JOIN server_settings ss ON ss.server_id=s.id
WHERE s.team_id=$1 AND s.deleted_at IS NULL AND `

// Only fixed table and class names form SQL. UUIDs and the authenticated team are bound.
// Services prefer their server relation. Other resources use the polymorphic destination.
func resourceQuery(kinds ...string) sqltext.SQL {
	var selects []sqltext.SQL
	for _, kind := range kinds {
		model, server := apiwrite.ModelOf(kind), sqltext.SQL("NULL::bigint")
		if kind == "service" {
			server = "server_id"
		}
		query := "SELECT id, " + sqltext.Quote(model.Class) + " AS class, environment_id, destination_type, destination_id, " + server + " AS server_id FROM " + sqltext.Name(model.Table) + " WHERE uuid=$2 AND deleted_at IS NULL"
		if kind == "standalone_postgresql" {
			query += " AND id<>0"
		}
		selects = append(selects, query)
	}
	return `SELECT r.id, r.class, p.uuid, e.uuid, COALESCE(r.server_id, d.server_id, w.server_id)
 FROM (` + sqltext.Join(selects, " UNION ALL ") + `) r
 JOIN environments e ON e.id=r.environment_id
 JOIN projects p ON p.id=e.project_id` + apiwrite.DestinationJoins + `
 WHERE p.team_id=$1`
}

var resourceQueries = map[string]sqltext.SQL{
	"Application": resourceQuery("application"),
	"Service":     resourceQuery("service"),
	"Database": resourceQuery(
		"standalone_postgresql", "standalone_redis", "standalone_mongodb", "standalone_mysql", "standalone_mariadb",
		"standalone_keydb", "standalone_dragonfly", "standalone_clickhouse", "standalone_influxdb", "standalone_sqlite",
	),
}

func lookup(ctx context.Context, db *sqltext.DB, p access.Principal, kind, uuid string) (target, error) {
	var t target
	var row *sql.Row
	if kind == "Server" {
		if !p.CanAccessServer(uuid) {
			return t, sql.ErrNoRows
		}
		t.class = apiwrite.ModelOf("server").Class
		row = db.QueryRowContext(ctx, settingsSQL+"s.uuid=$2", p.TeamID, uuid)
	} else {
		var project, environment string
		var server sql.NullInt64
		if err := db.QueryRowContext(ctx, resourceQueries[kind], p.TeamID, uuid).Scan(&t.id, &t.class, &project, &environment, &server); err != nil {
			return t, err
		}
		if !p.CanReadResource(project, environment, uuid) {
			return t, sql.ErrNoRows
		}
		if !server.Valid {
			return t, nil
		}
		row = db.QueryRowContext(ctx, settingsSQL+"s.id=$2", p.TeamID, server.Int64)
	}
	err := row.Scan(&t.server, &t.metrics, &t.traffic, &t.days, &t.ipMode)
	return t, err
}

func Server(c *api.Context)      { showMetrics(c, "Server") }
func Application(c *api.Context) { showMetrics(c, "Application") }
func Database(c *api.Context)    { showMetrics(c, "Database") }

func ApplicationTraffic(c *api.Context) { showTraffic(c, "Application") }
func ServiceTraffic(c *api.Context)     { showTraffic(c, "Service") }

func invalid(c *api.Context, fields map[string][]string) {
	apipage.Write(c.W, 422, map[string]any{"message": "Validation failed.", "errors": fields})
}

// load finds the target. When it returns false, it has answered the request.
func load(c *api.Context, kind string) (target, bool) {
	t, err := lookup(c.R.Context(), c.DB, c.P, kind, c.R.PathValue("uuid"))
	if errors.Is(err, sql.ErrNoRows) {
		apipage.Message(c.W, 404, kind+" not found.")
		return t, false
	}
	if err != nil {
		apipage.Message(c.W, 503, "Service unavailable.")
		return t, false
	}
	return t, true
}

// connect gives what a read from the server of the target needs. No transaction is open after it.
func connect(ctx context.Context, c *api.Context, t target) (*serverstate.Env, *serverstate.Server, error) {
	if c.Write == nil || c.Write.Remote == nil {
		return nil, nil, errors.New("metrics: the API has no connection to servers")
	}
	env, err := serverstate.RequestEnv(c.Write.ActingAsToken(c.R, c.P), c.Version, c.Root)
	if err != nil {
		return nil, nil, err
	}
	server, err := serverstate.Load(ctx, c.DB, t.server)
	return env, server, err
}

func showTraffic(c *api.Context, kind string) {
	t, ok := load(c, kind)
	if !ok {
		return
	}
	span, _ := query(c.R.URL.Query(), "range", "24h")
	if span != "24h" && span != "7d" && span != "30d" {
		invalid(c, map[string][]string{"range": {"The selected range is invalid."}})
		return
	}
	if !t.traffic {
		apipage.Write(c.W, 200, sentineltraffic.Format(span, c.P.Sensitive, nil))
		return
	}
	captures, err := readTraffic(c, t, span, kind == "Service")
	if err != nil {
		log.Print("api: cannot read the traffic analytics from Sentinel")
		apipage.Message(c.W, 502, "Failed to fetch traffic analytics from Sentinel.")
		return
	}
	apipage.Write(c.W, 200, sentineltraffic.Format(span, c.P.Sensitive, captures))
}

func readTraffic(c *api.Context, t target, span string, service bool) ([]sentineltraffic.Capture, error) {
	ctx, cancel := context.WithTimeout(c.R.Context(), readLimit)
	defer cancel()
	env, server, err := connect(ctx, c, t)
	if err != nil {
		return nil, err
	}
	uuid := c.R.PathValue("uuid")
	client := &sentineltraffic.Client{Env: env, Server: server, UUID: uuid, Range: span, Sensitive: c.P.Sensitive, IPMode: t.ipMode}
	captures, err := client.Collect(ctx)
	if err != nil {
		return nil, err
	}
	return captures, sentineltraffic.AddDomains(ctx, c.DB, service, t.id, uuid, captures)
}

func showMetrics(c *api.Context, kind string) {
	t, ok := load(c, kind)
	if !ok {
		return
	}
	window, failures := parseWindow(c.R.URL.Query(), t.days, kind == "Server", time.Now().UTC())
	if len(failures) > 0 {
		invalid(c, failures)
		return
	}
	metrics, err := readMetrics(c, t, window, kind != "Server")
	if err != nil {
		log.Print("api: cannot read the metrics from Sentinel")
		apipage.Message(c.W, 502, "Failed to fetch metrics from Sentinel.")
		return
	}
	apipage.Write(c.W, 200, metrics)
}

// readMetrics reads each type with its own command, as PHP does. A type is null when metrics are off or the server does not answer.
func readMetrics(c *api.Context, t target, w window, resource bool) (*apiwrite.Map, error) {
	ctx, cancel := context.WithTimeout(c.R.Context(), readLimit)
	defer cancel()
	source := &sentinelmetrics.Source{Enabled: t.metrics, Class: t.class, UUID: c.R.PathValue("uuid"), Resource: resource, To: w.to}
	if t.metrics {
		var err error
		if source.Env, source.Server, err = connect(ctx, c, t); err != nil {
			return nil, err
		}
	}
	out := apiwrite.M()
	for _, kind := range w.types {
		if out.Has(kind) {
			continue
		}
		if err := source.Prefetch(ctx, []string{kind}, w.minutes); err != nil {
			return nil, err
		}
		values, err := source.Metrics(kind, w.minutes)
		if err != nil {
			return nil, err
		}
		out.Set(kind, values)
	}
	return out, nil
}
