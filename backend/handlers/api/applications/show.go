// Package applications serves the application routes of the API: it reads, creates, changes, deletes, starts and stops
// applications, with their archives, previews, destinations, logs and commands. It ports ApplicationsController,
// StaticSiteArchivesController and ApplicationPreviewsController.
package applications

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiview"
)

// Index lists the applications of the team.
func Index(c *api.Context) {
	setHeaders(c.W)
	filter := c.R.URL.Query()
	errs := validate(filter)
	limit, offset, failure := apipage.Pagination(c.R.URL.RawQuery)
	if failure != nil {
		for key, messages := range failure.Errors {
			errs[key] = messages
		}
	}
	if len(errs) > 0 {
		respond(c.W, 422, map[string]any{"message": "Validation failed.", "errors": errs})
		return
	}
	fetch(c, apiview.ApplicationReader{Limit: limit, Offset: offset}, "list", filter)
}

// Show gives one application with its settings.
func Show(c *api.Context) {
	setHeaders(c.W)
	if c.R.PathValue("uuid") == "0" {
		respond(c.W, 400, map[string]string{"message": "UUID is required."})
		return
	}
	fetch(c, apiview.ApplicationReader{}, "detail", url.Values{})
}

// Storages lists the volumes and files of an application.
func Storages(c *api.Context) {
	setHeaders(c.W)
	fetch(c, apiview.ApplicationReader{}, "storages", url.Values{})
}

// Destinations lists the destinations of an application.
func Destinations(c *api.Context) {
	setHeaders(c.W)
	fetch(c, apiview.ApplicationReader{}, "destinations", url.Values{})
}

func setHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
}

func respond(w http.ResponseWriter, code int, v any) {
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fetch(c *api.Context, q apiview.ApplicationReader, kind string, filter url.Values) {
	q.DB, q.Principal, q.Servers = c.DB, c.P, make(map[int64]map[string]any)
	result, err := q.Fetch(c.R.Context(), kind, c.R.PathValue("uuid"), filter, c.W.Header())
	if errors.Is(err, sql.ErrNoRows) {
		respond(c.W, 404, map[string]string{"message": "Application not found."})
		return
	}
	if err != nil {
		respond(c.W, 500, map[string]string{"message": "Server Error"})
		return
	}
	respond(c.W, 200, result)
}

func validate(values url.Values) map[string][]string {
	errs := map[string][]string{}
	for _, key := range []string{"name", "status", "project_uuid", "environment_uuid", "server_uuid", "tag"} {
		name := strings.ReplaceAll(key, "_", " ")
		add := func(rule string) { errs[key] = append(errs[key], "The "+name+" field "+rule+".") }
		for k := range values {
			if strings.HasPrefix(k, key+"[") {
				add("must be a string")
				break
			}
		}
		if !values.Has(key) {
			continue
		}
		value := strings.TrimSpace(values[key][len(values[key])-1])
		values.Set(key, value)
		if utf8.RuneCountInString(value) > 255 {
			add("must not be greater than 255 characters")
		}
	}
	return errs
}
