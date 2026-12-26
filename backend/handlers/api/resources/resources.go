// Package resources lists the resources visible to the token team, and has the move, migrate and clone actions
// of applications, databases and services.
package resources

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apiview"
)

// Index lists the applications, services and databases of the team.
func Index(c *api.Context) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.Header().Set("Cache-Control", "no-cache, private")
	data, err := resources(c.R.Context(), c.DB, c.P)
	if err != nil {
		c.W.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(c.W).Encode(map[string]string{"message": "Server Error"})
		return
	}
	json.NewEncoder(c.W).Encode(data)
}

func resources(ctx context.Context, db *sql.DB, p access.Principal) ([]map[string]any, error) {
	apps, err := apiview.ApplicationResources(ctx, db, p)
	if err != nil {
		return nil, err
	}
	services, err := apiview.ServiceResources(ctx, db, p)
	if err != nil {
		return nil, err
	}
	databases, err := apiview.DatabaseResources(ctx, db, p)
	if err != nil {
		return nil, err
	}
	for _, app := range apps {
		app["type"] = "application"
	}
	for _, service := range services {
		service["type"] = "service"
	}
	return append(append(apps, services...), databases...), nil
}
