// Package resources lists the resources visible to the token team, and has the move, migrate and clone actions
// of applications, databases and services.
package resources

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"

	"app/internal/access"
	"app/internal/apiview"
)

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	data, err := resources(r.Context(), db, p)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"message": "Server Error"})
		return
	}
	json.NewEncoder(w).Encode(data)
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
