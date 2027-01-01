// Package services handles the API routes of services and of their applications and databases.
package services

import (
	"database/sql"
	"errors"
	"strconv"

	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiview"
	"app/models"
)

// find gives the service of the route. It answers the request itself when there is none: with required for a route without a UUID, and with
// missing for an unknown service.
func find(c *api.Context, required, missing string) (apiview.ServiceRecord, bool) {
	uuid := c.R.PathValue("uuid")
	if uuid == "" || uuid == "0" {
		apipage.Message(c.W, 404, required)
		return apiview.ServiceRecord{}, false
	}
	services, err := apiview.ListServices(c.R.Context(), c.DB, c.P, uuid, apiview.ServiceFilters{})
	if err != nil {
		apipage.Failed(c.W)
		return apiview.ServiceRecord{}, false
	}
	if len(services) == 0 {
		apipage.Message(c.W, 404, missing)
		return apiview.ServiceRecord{}, false
	}
	return services[0], true
}

// Index lists the services of the team.
func Index(c *api.Context) {
	q, invalid := parseFilters(c.R.URL.RawQuery)
	if len(invalid) > 0 {
		apipage.Write(c.W, 422, apiview.ServiceItem{"message": "Validation failed.", "errors": invalid})
		return
	}
	services, err := apiview.ListServices(c.R.Context(), c.DB, c.P, "", q)
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	out, total, err := apiview.HydrateServices(c.R.Context(), c.DB, c.P, services, q, false)
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	if q.Limit > 0 {
		c.W.Header().Set("X-Total-Count", strconv.Itoa(total))
	}
	apipage.Write(c.W, 200, out)
}

// Show gives one service with its applications and databases.
func Show(c *api.Context) {
	service, ok := find(c, "UUID is required.", "Service not found.")
	if !ok {
		return
	}
	out, _, err := apiview.HydrateServices(c.R.Context(), c.DB, c.P, []apiview.ServiceRecord{service}, apiview.ServiceFilters{}, false)
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	apipage.Write(c.W, 200, out[0])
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
		apipage.Write(c.W, 200, items)
	}
}

func showPart(c *api.Context, app bool, uuid, missing string) {
	items, ok := parts(c, app)
	if !ok {
		return
	}
	for _, item := range items {
		if item["uuid"] == uuid {
			apipage.Write(c.W, 200, item)
			return
		}
	}
	apipage.Message(c.W, 404, missing)
}

func parts(c *api.Context, app bool) ([]apiview.ServiceItem, bool) {
	service, ok := find(c, "Service not found.", "Service not found.")
	if !ok {
		return nil, false
	}
	items, err := apiview.LoadServiceChildren(c.R.Context(), c.DB, c.P.TeamID, []int64{service.ID}, app)
	if err != nil {
		apipage.Failed(c.W)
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
		apipage.Failed(c.W)
		return
	}
	apipage.Write(c.W, 200, out)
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
	exists, err := models.Exists[models.ServiceDatabase](c.ModelContext(), "service_id=$1 AND uuid=$2 AND application_id IS NULL", service.ID, database)
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	if !exists {
		apipage.Message(c.W, 404, "Service database not found.")
		return
	}
	showActivity(c, service, database, "Database import not found.")
}

func showActivity(c *api.Context, service apiview.ServiceRecord, database, missing string) {
	item, err := activity(c.R.Context(), c.DB, c.P, service, c.R.PathValue("activity_id"), database)
	if errors.Is(err, sql.ErrNoRows) {
		apipage.Message(c.W, 404, missing)
		return
	}
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	apipage.Write(c.W, 200, item)
}
