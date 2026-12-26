// Package metrics serves the local portion of the metrics and traffic APIs.
// Enabled remote reads require the PHP Sentinel transport during the pilot.
package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/api"
	"app/internal/sentineltraffic"
)

type settings struct {
	metrics, traffic bool
	days             int
}

const settingsSQL = `SELECT ss.is_metrics_enabled, ss.is_traffic_analytics_enabled, ss.sentinel_metrics_history_days
FROM servers s JOIN server_settings ss ON ss.server_id=s.id
WHERE s.team_id=$1 AND s.deleted_at IS NULL AND `

// Only fixed table names form SQL. UUIDs and the authenticated team are bound.
// Services prefer their server relation. Other resources use the polymorphic destination.
func resourceQuery(tables ...string) string {
	var selects []string
	for _, table := range tables {
		server := "NULL::bigint"
		if table == "services" {
			server = "server_id"
		}
		query := "SELECT environment_id, destination_type, destination_id, " + server + " AS server_id FROM " + table + " WHERE uuid=$2 AND deleted_at IS NULL"
		if table == "standalone_postgresqls" {
			query += " AND id<>0"
		}
		selects = append(selects, query)
	}
	return `SELECT p.uuid, e.uuid, COALESCE(r.server_id, d.server_id, sw.server_id)
 FROM (` + strings.Join(selects, " UNION ALL ") + `) r
 JOIN environments e ON e.id=r.environment_id
 JOIN projects p ON p.id=e.project_id
 LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers sw ON sw.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker'
 WHERE p.team_id=$1`
}

var resourceQueries = map[string]string{
	"Application": resourceQuery("applications"),
	"Service":     resourceQuery("services"),
	"Database": resourceQuery(
		"standalone_postgresqls", "standalone_redis", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs",
		"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_sqlites",
	),
}

func lookup(ctx context.Context, db *sql.DB, p access.Principal, kind, uuid string) (settings, error) {
	var s settings
	var row *sql.Row
	if kind == "Server" {
		if !p.CanAccessServer(uuid) {
			return s, sql.ErrNoRows
		}
		row = db.QueryRowContext(ctx, settingsSQL+"s.uuid=$2", p.TeamID, uuid)
	} else {
		var project, environment string
		var id sql.NullInt64
		if err := db.QueryRowContext(ctx, resourceQueries[kind], p.TeamID, uuid).Scan(&project, &environment, &id); err != nil {
			return s, err
		}
		if !p.CanReadResource(project, environment, uuid) {
			return s, sql.ErrNoRows
		}
		if !id.Valid {
			return s, nil
		}
		row = db.QueryRowContext(ctx, settingsSQL+"s.id=$2", p.TeamID, id.Int64)
	}
	err := row.Scan(&s.metrics, &s.traffic, &s.days)
	return s, err
}

func Server(c *api.Context)      { showMetrics(c, "Server") }
func Application(c *api.Context) { showMetrics(c, "Application") }
func Database(c *api.Context)    { showMetrics(c, "Database") }

func ApplicationTraffic(c *api.Context) { showTraffic(c, "Application") }
func ServiceTraffic(c *api.Context)     { showTraffic(c, "Service") }

func respond(c *api.Context, code int, body any) {
	c.W.WriteHeader(code)
	json.NewEncoder(c.W).Encode(body)
}

func invalid(c *api.Context, fields map[string][]string) {
	respond(c, 422, map[string]any{"message": "Validation failed.", "errors": fields})
}

// load sets the headers and reads the settings. When it returns false, it has answered the request.
func load(c *api.Context, kind string) (settings, bool) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.Header().Set("Cache-Control", "no-cache, private")
	s, err := lookup(c.R.Context(), c.DB, c.P, kind, c.R.PathValue("uuid"))
	if errors.Is(err, sql.ErrNoRows) {
		respond(c, 404, map[string]string{"message": kind + " not found."})
		return s, false
	}
	if err != nil {
		respond(c, 503, map[string]string{"message": "Service unavailable."})
		return s, false
	}
	return s, true
}

func showTraffic(c *api.Context, kind string) {
	s, ok := load(c, kind)
	if !ok {
		return
	}
	span, _ := query(c.R.URL.Query(), "range", "24h")
	if span != "24h" && span != "7d" && span != "30d" {
		invalid(c, map[string][]string{"range": {"The selected range is invalid."}})
		return
	}
	if !s.traffic {
		respond(c, 200, sentineltraffic.Format(span, c.P.Sensitive, nil))
		return
	}
	needsPHP(c)
}

func showMetrics(c *api.Context, kind string) {
	s, ok := load(c, kind)
	if !ok {
		return
	}
	window, failures := parseWindow(c.R.URL.Query(), s.days, kind == "Server", time.Now().UTC())
	if len(failures) > 0 {
		invalid(c, failures)
		return
	}
	if !s.metrics {
		result, err := formatMetrics(window, kind == "Server", nil)
		if err != nil {
			respond(c, 502, map[string]string{"message": "Failed to fetch metrics from Sentinel."})
			return
		}
		respond(c, 200, result)
		return
	}
	needsPHP(c)
}

// No remote calls in this read-only pilot. Do not present missing telemetry
// as a disabled server or as a successful response with no samples.
func needsPHP(c *api.Context) {
	respond(c, 503, map[string]string{"message": "Live Sentinel data requires the PHP backend."})
}
