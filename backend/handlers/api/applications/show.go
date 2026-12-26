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

	"app/internal/access"
	"app/internal/apipage"
	"app/internal/apiview"
)

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, kind string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	respond := func(code int, v any) { w.WriteHeader(code); json.NewEncoder(w).Encode(v) }
	uuid := r.PathValue("uuid")
	if kind == "detail" && uuid == "0" {
		respond(400, map[string]string{"message": "UUID is required."})
		return
	}
	q := apiview.ApplicationReader{DB: db, Principal: p, Servers: make(map[int64]map[string]any)}
	filter := url.Values{}
	if kind == "list" {
		filter = r.URL.Query()
		errs := validate(filter)
		limit, offset, failure := apipage.Pagination(r.URL.RawQuery)
		if failure != nil {
			for key, messages := range failure.Errors {
				errs[key] = messages
			}
		}
		q.Limit, q.Offset = limit, offset
		if len(errs) > 0 {
			respond(422, map[string]any{"message": "Validation failed.", "errors": errs})
			return
		}
	}
	result, err := q.Fetch(r.Context(), kind, uuid, filter, w.Header())
	if errors.Is(err, sql.ErrNoRows) {
		respond(404, map[string]string{"message": "Application not found."})
		return
	}
	if err != nil {
		respond(500, map[string]string{"message": "Server Error"})
		return
	}
	respond(200, result)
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
