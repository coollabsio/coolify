// Package databases handles the API routes of the standalone databases, their backups and imports, and reads the
// backup schedules of storages.
package databases

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"app/internal/access"
	"app/internal/apipage"
	"app/internal/apiview"
	"app/internal/apiwrite"
	"app/internal/redaction"
)

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func result(w http.ResponseWriter, v any, err error) {
	if err != nil {
		reply(w, 503, map[string]string{"message": "Service unavailable."})
		return
	}
	reply(w, 200, v)
}

func listFilters(r *http.Request) (apiview.DatabaseFilters, int64, int64, map[string][]string) {
	var f apiview.DatabaseFilters
	errs := map[string][]string{}
	size, offset, invalid := apipage.Pagination(r.URL.RawQuery)
	if invalid != nil {
		errs = invalid.Errors
	}
	names := map[string]*string{"name": &f.Name, "status": &f.Status, "server_uuid": &f.Server, "project_uuid": &f.Project, "environment_uuid": &f.Environment}
	for k, values := range r.URL.Query() {
		k, _, array := strings.Cut(k, "[")
		field, ok := names[k]
		if !ok {
			continue
		}
		label := strings.ReplaceAll(k, "_", " ")
		value := strings.TrimSpace(values[len(values)-1])
		if array {
			errs[k] = []string{"The " + label + " field must be a string."}
		} else if utf8.RuneCountInString(value) > 255 {
			errs[k] = []string{"The " + label + " field must not be greater than 255 characters."}
		}
		*field = value
	}
	return f, size, offset, errs
}

func List(w http.ResponseWriter, r *http.Request, db *sql.DB, write *apiwrite.Service, p access.Principal) {
	f, size, offset, errs := listFilters(r)
	if len(errs) > 0 {
		reply(w, 422, map[string]any{"message": "Validation failed.", "errors": errs})
		return
	}
	records, err := apiview.QueryDatabases(r.Context(), db, p, f)
	if err != nil {
		result(w, nil, err)
		return
	}
	// Apply pagination after checking each grant so inaccessible rows never
	// contribute to the total or displace authorized records.
	total := int64(len(records))
	if size > 0 {
		offset = min(total, offset)
		records = records[offset:min(total, offset+size)]
	}
	databases := make([]BackupDatabase, len(records))
	for i, rec := range records {
		databases[i] = BackupDatabase{Model: rec.Morph(), ID: rec.ID, Sensitive: rec.Sensitive}
	}
	configs, err := LatestBackups(r.Context(), db, write, p, databases)
	if err != nil {
		result(w, nil, err)
		return
	}
	servers := map[int64]map[string]any{}
	items := make([]map[string]any, 0, len(records))
	for _, rec := range records {
		d, err := rec.Payload(r.Context(), db, p, false, servers)
		if err != nil {
			result(w, nil, err)
			return
		}
		d["backup_configs"] = []any{}
		if value, ok := configs[rec.Morph()+":"+strconv.FormatInt(rec.ID, 10)]; ok {
			d["backup_configs"] = value
		}
		items = append(items, d)
	}
	if size > 0 {
		w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
	}
	result(w, items, nil)
}

func lookup(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) (apiview.DatabaseRecord, bool) {
	uuid := r.PathValue("uuid")
	if uuid == "" || uuid == "0" {
		reply(w, 404, map[string]string{"message": "UUID is required."})
		return apiview.DatabaseRecord{}, false
	}
	records, err := apiview.QueryDatabases(r.Context(), db, p, apiview.DatabaseFilters{UUID: uuid})
	if err != nil {
		result(w, nil, err)
		return apiview.DatabaseRecord{}, false
	}
	if len(records) != 1 {
		reply(w, 404, map[string]string{"message": "Database not found."})
		return apiview.DatabaseRecord{}, false
	}
	return records[0], true
}

func Show(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	rec, ok := lookup(w, r, db, p)
	if !ok {
		return
	}
	d, err := rec.Payload(r.Context(), db, p, false, map[int64]map[string]any{})
	result(w, d, err)
}

func Storages(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	rec, ok := lookup(w, r, db, p)
	if !ok {
		return
	}
	data, err := apiview.ApplicationStorages(r.Context(), db, rec.Morph(), rec.ID, rec.Sensitive)
	result(w, data, err)
}

func ImportStatus(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	rec, ok := lookup(w, r, db, p)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("activity_id"), 10, 64)
	var raw []byte
	var log string
	if err == nil && id > 0 {
		err = db.QueryRowContext(r.Context(), `
  SELECT row_to_json(import),log FROM (
   SELECT id,properties->'status' AS status,properties->'exitCode' AS exit_code,NULL::text AS output,
    to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
    to_char(updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at,
    CASE WHEN properties->>'status' IN ('finished','error','killed','cancelled','closed')
      THEN to_char(updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') END AS finished_at
   FROM activity_log WHERE id=$1 AND properties->>'team_id'=$2 AND properties->>'type_uuid'=$3
   AND properties->>'operation'='database_import'
  ) import, LATERAL (SELECT COALESCE(description,'') AS log FROM activity_log WHERE id=import.id) entry`, id, strconv.FormatInt(p.TeamID, 10), rec.UUID).Scan(&raw, &log)
	} else {
		err = sql.ErrNoRows
	}
	if errors.Is(err, sql.ErrNoRows) {
		reply(w, 404, map[string]string{"message": "Database import not found."})
		return
	}
	var data map[string]json.RawMessage
	if err == nil {
		err = json.Unmarshal(raw, &data)
	}
	if err == nil && rec.Sensitive && p.CanManageEnvironment(rec.Project, rec.Environment, rec.UUID) {
		var output string
		if output, err = redaction.ActivityOutput(log); err == nil {
			data["output"], err = json.Marshal(output)
		}
	}
	result(w, data, err)
}
