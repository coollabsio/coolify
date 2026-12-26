package servers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/access"
	"app/internal/apiview"
)

func Resources(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, uuid string) {
	items, err := apiview.ServerResources(r.Context(), db, p, uuid)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"message": "Server not found."})
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"message": "Server Error"})
	default:
		json.NewEncoder(w).Encode(items)
	}
}
