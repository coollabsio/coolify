// Package services handles the API routes of services and of their applications and databases.
package services

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"app/internal/api"
	"app/internal/apiview"
)

func setHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
}

func respond(w http.ResponseWriter, code int, msg string) {
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(apiview.ServiceItem{"message": msg})
}

func failure(w http.ResponseWriter) { respond(w, 500, "Server Error") }

// find gives the service of the route. It answers the request itself when there is none: with required for a route without a UUID, and with
// missing for an unknown service.
func find(c *api.Context, required, missing string) (apiview.ServiceRecord, bool) {
	setHeaders(c.W)
	uuid := c.R.PathValue("uuid")
	if uuid == "" || uuid == "0" {
		respond(c.W, 404, required)
		return apiview.ServiceRecord{}, false
	}
	services, err := apiview.ListServices(c.R.Context(), c.DB, c.P, uuid, apiview.ServiceFilters{})
	if err != nil {
		failure(c.W)
		return apiview.ServiceRecord{}, false
	}
	if len(services) == 0 {
		respond(c.W, 404, missing)
		return apiview.ServiceRecord{}, false
	}
	return services[0], true
}

// Index lists the services of the team.
func Index(c *api.Context) {
	setHeaders(c.W)
	q, invalid := parseFilters(c.R.URL.RawQuery)
	if len(invalid) > 0 {
		c.W.WriteHeader(422)
		json.NewEncoder(c.W).Encode(apiview.ServiceItem{"message": "Validation failed.", "errors": invalid})
		return
	}
	services, err := apiview.ListServices(c.R.Context(), c.DB, c.P, "", q)
	if err != nil {
		failure(c.W)
		return
	}
	out, total, err := apiview.HydrateServices(c.R.Context(), c.DB, c.P, services, q, false)
	if err != nil {
		failure(c.W)
		return
	}
	if q.Limit > 0 {
		c.W.Header().Set("X-Total-Count", strconv.Itoa(total))
	}
	json.NewEncoder(c.W).Encode(out)
}

// Show gives one service with its applications and databases.
func Show(c *api.Context) {
	service, ok := find(c, "UUID is required.", "Service not found.")
	if !ok {
		return
	}
	out, _, err := apiview.HydrateServices(c.R.Context(), c.DB, c.P, []apiview.ServiceRecord{service}, apiview.ServiceFilters{}, false)
	if err != nil {
		failure(c.W)
		return
	}
	json.NewEncoder(c.W).Encode(out[0])
}

// Applications lists the applications of a service.
func Applications(c *api.Context) { listParts(c, true) }

// ShowApplication gives one application of a service.
func ShowApplication(c *api.Context) {
	showPart(c, true, c.R.PathValue("app_uuid"), "Service application not found.")
}

// Databases lists the databases of a service.
func Databases(c *api.Context) { listParts(c, false) }

// ShowDatabase gives one database of a service.
func ShowDatabase(c *api.Context) {
	showPart(c, false, c.R.PathValue("database_uuid"), "Service database not found.")
}

func listParts(c *api.Context, app bool) {
	if items, ok := parts(c, app); ok {
		json.NewEncoder(c.W).Encode(items)
	}
}

func showPart(c *api.Context, app bool, uuid, missing string) {
	items, ok := parts(c, app)
	if !ok {
		return
	}
	for _, item := range items {
		if item["uuid"] == uuid {
			json.NewEncoder(c.W).Encode(item)
			return
		}
	}
	respond(c.W, 404, missing)
}

func parts(c *api.Context, app bool) ([]apiview.ServiceItem, bool) {
	service, ok := find(c, "Service not found.", "Service not found.")
	if !ok {
		return nil, false
	}
	items, err := apiview.LoadServiceChildren(c.R.Context(), c.DB, c.P.TeamID, []int64{service.ID}, app)
	if err != nil {
		failure(c.W)
		return nil, false
	}
	out := []apiview.ServiceItem{}
	for _, item := range items[service.ID] {
		delete(item, "id")
		if !app {
			delete(item, "service_id")
		}
		out = append(out, item)
	}
	return out, true
}

// Storages lists the volumes and files of a service.
func Storages(c *api.Context) {
	service, ok := find(c, "Service not found.", "Service not found.")
	if !ok {
		return
	}
	out, err := storages(c.R.Context(), c.DB, c.P, service)
	if err != nil {
		failure(c.W)
		return
	}
	json.NewEncoder(c.W).Encode(out)
}

// ShowActivity gives the state of a command that runs for a service.
func ShowActivity(c *api.Context) {
	if service, ok := find(c, "Service not found.", "Service not found."); ok {
		showActivity(c, service, "", "Activity not found.")
	}
}

// ImportStatus gives the state of an import into a database of a service.
func ImportStatus(c *api.Context) {
	service, ok := find(c, "Service not found.", "Service database not found.")
	if !ok {
		return
	}
	database := c.R.PathValue("database_uuid")
	var exists bool
	err := c.DB.QueryRowContext(c.R.Context(), `SELECT EXISTS (SELECT 1 FROM service_databases WHERE service_id=$1 AND uuid=$2 AND application_id IS NULL AND deleted_at IS NULL)`, service.ID, database).Scan(&exists)
	if err != nil {
		failure(c.W)
		return
	}
	if !exists {
		respond(c.W, 404, "Service database not found.")
		return
	}
	showActivity(c, service, database, "Database import not found.")
}

func showActivity(c *api.Context, service apiview.ServiceRecord, database, missing string) {
	item, err := activity(c.R.Context(), c.DB, c.P, service, c.R.PathValue("activity_id"), database)
	if errors.Is(err, sql.ErrNoRows) {
		respond(c.W, 404, missing)
		return
	}
	if err != nil {
		failure(c.W)
		return
	}
	json.NewEncoder(c.W).Encode(item)
}
