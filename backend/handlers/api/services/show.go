// Package services handles the API routes of services and of their applications and databases.
package services

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"app/internal/access"
	"app/internal/apiview"
)

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, endpoint string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	respond := func(code int, msg string) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(apiview.ServiceItem{"message": msg})
	}
	failure := func() { respond(500, "Server Error") }
	ctx := r.Context()
	uuid := r.PathValue("uuid")
	var q apiview.ServiceFilters
	if endpoint == "list" {
		var invalid map[string][]string
		q, invalid = parseFilters(r.URL.RawQuery)
		if len(invalid) > 0 {
			w.WriteHeader(422)
			json.NewEncoder(w).Encode(apiview.ServiceItem{"message": "Validation failed.", "errors": invalid})
			return
		}
	} else if uuid == "" || uuid == "0" {
		if endpoint == "service" {
			respond(404, "UUID is required.")
		} else {
			respond(404, "Service not found.")
		}
		return
	}
	services, err := apiview.ListServices(ctx, db, p, uuid, q)
	if err != nil {
		failure()
		return
	}
	if endpoint == "import" {
		if len(services) == 0 {
			respond(404, "Service database not found.")
			return
		}
		var exists bool
		err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM service_databases WHERE service_id=$1 AND uuid=$2 AND application_id IS NULL AND deleted_at IS NULL)`, services[0].ID, r.PathValue("database_uuid")).Scan(&exists)
		if err != nil {
			failure()
			return
		}
		if !exists {
			respond(404, "Service database not found.")
			return
		}
	}
	if endpoint != "list" && len(services) == 0 {
		respond(404, "Service not found.")
		return
	}
	switch endpoint {
	case "service", "list":
		out, total, err := apiview.HydrateServices(ctx, db, p, services, q, false)
		if err != nil {
			failure()
			return
		}
		if endpoint == "service" {
			json.NewEncoder(w).Encode(out[0])
			return
		}
		if q.Limit > 0 {
			w.Header().Set("X-Total-Count", strconv.Itoa(total))
		}
		json.NewEncoder(w).Encode(out)
	case "activity", "import":
		item, err := activity(ctx, db, p, services[0], r.PathValue("activity_id"), r.PathValue("database_uuid"))
		if errors.Is(err, sql.ErrNoRows) {
			if endpoint == "import" {
				respond(404, "Database import not found.")
			} else {
				respond(404, "Activity not found.")
			}
			return
		}
		if err != nil {
			failure()
			return
		}
		json.NewEncoder(w).Encode(item)
	case "storages":
		out, err := storages(ctx, db, p, services[0])
		if err != nil {
			failure()
			return
		}
		json.NewEncoder(w).Encode(out)
	case "applications", "databases":
		app := endpoint == "applications"
		items, err := apiview.LoadServiceChildren(ctx, db, p.TeamID, []int64{services[0].ID}, app)
		if err != nil {
			failure()
			return
		}
		id, msg := r.PathValue("database_uuid"), "Service database not found."
		if app {
			id, msg = r.PathValue("app_uuid"), "Service application not found."
		}
		out := []apiview.ServiceItem{}
		for _, c := range items[services[0].ID] {
			delete(c, "id")
			if !app {
				delete(c, "service_id")
			}
			if id == "" {
				out = append(out, c)
			} else if c["uuid"] == id {
				json.NewEncoder(w).Encode(c)
				return
			}
		}
		if id != "" {
			respond(404, msg)
			return
		}
		json.NewEncoder(w).Encode(out)
	}
}
