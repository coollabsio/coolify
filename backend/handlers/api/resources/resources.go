// Package resources lists the resources visible to the token team, and has the move, migrate and clone actions
// of applications, databases and services.
package resources

import (
	"context"
	"net/http"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiview"
	"app/internal/sqltext"
)

// Index lists the applications, services and databases of the team.
func Index(c *api.Context) {
	data, err := resources(c.R.Context(), c.DB, c.P)
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	apipage.Write(c.W, http.StatusOK, data)
}

func resources(ctx context.Context, db *sqltext.DB, p access.Principal) ([]map[string]any, error) {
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
