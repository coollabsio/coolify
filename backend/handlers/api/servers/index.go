// Package servers has the server routes of the API: the servers, their settings, and the services on them
// (proxy, Sentinel, log drains, tunnel, cleanup, image scanning and registries).
package servers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apiview"
)

// Index lists the servers of the team that the caller can read.
func Index(c *api.Context) {
	answer(c, func() (any, error) { return listServers(c.R.Context(), c.DB, c.P) })
}

// Show returns one server, with its resources when the request has ?resources=1.
func Show(c *api.Context) {
	ctx, uuid := c.R.Context(), c.R.PathValue("uuid")
	answer(c, func() (any, error) {
		server, err := apiview.ReadServer(c.DB.QueryRowContext(ctx, apiview.ServerProjection(c.P, false, false)+" AND s.uuid=$2", c.P.TeamID, uuid), c.P, false, false)
		if v := c.R.URL.Query().Get("resources"); err == nil && v != "" && v != "0" {
			server["resources"], err = apiview.ServerResources(ctx, c.DB, c.P, uuid)
		}
		return server, err
	})
}

func Domains(c *api.Context) {
	answer(c, func() (any, error) { return domains(c.R, c.DB, c.P, c.R.PathValue("uuid")) })
}

func DockerCleanupExecutions(c *api.Context) {
	answer(c, func() (any, error) { return executions(c.W, c.R, c.DB, c.P, c.R.PathValue("uuid")) })
}

func DockerCleanup(c *api.Context)    { showSetting(c, "docker-cleanup") }
func CloudflareTunnel(c *api.Context) { showSetting(c, "cloudflare-tunnel") }
func Sentinel(c *api.Context)         { showSetting(c, "sentinel") }
func LogDrains(c *api.Context)        { showSetting(c, "log-drains") }
func ImageScanning(c *api.Context)    { showSetting(c, "image-scanning") }

func showSetting(c *api.Context, action string) {
	answer(c, func() (any, error) {
		return setting(c.R.Context(), c.DB, c.P, c.Effects, c.R.PathValue("uuid"), action)
	})
}

// answer sets the headers, reads the result and writes it or its error.
func answer(c *api.Context, read func() (any, error)) {
	w := c.W
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	result, err := read()
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(404)
		result = object{"message": "Server not found."}
	case errors.Is(err, errAppNotFound):
		w.WriteHeader(404)
		result = object{"message": "Application not found."}
	case errors.Is(err, errForbidden):
		c.Effects.AuditPolicyDenied(c.R, c.DB, c.Cloud, &c.P)
		w.WriteHeader(403)
		result = object{"message": "You are not authorized to perform this action.", "error": "Unauthorized"}
	case err != nil:
		w.WriteHeader(500)
		result = object{"message": "Server Error"}
	}
	json.NewEncoder(w).Encode(result)
}

type object = map[string]any

var errForbidden = errors.New("server role required")

func listServers(ctx context.Context, db *sql.DB, p access.Principal) ([]object, error) {
	rows, err := db.QueryContext(ctx, apiview.ServerProjection(p, true, false)+` ORDER BY s.id`, p.TeamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []object{}
	for rows.Next() {
		server, err := apiview.ReadServer(rows, p, true, false)
		if err != nil {
			return nil, err
		}
		if p.CanAccessServer(server["uuid"].(string)) {
			items = append(items, server)
		}
	}
	return items, rows.Err()
}
