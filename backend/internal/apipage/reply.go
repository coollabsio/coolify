package apipage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
)

func Reply(w http.ResponseWriter, value any, err error, missing string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusNotFound)
		value = map[string]string{"message": missing}
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
		value = map[string]string{"message": "Server Error"}
	}
	json.NewEncoder(w).Encode(value)
}
