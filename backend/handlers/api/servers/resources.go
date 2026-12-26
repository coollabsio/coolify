package servers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/api"
	"app/internal/apiview"
)

func Resources(c *api.Context) {
	w := c.W
	items, err := apiview.ServerResources(c.R.Context(), c.DB, c.P, c.R.PathValue("uuid"))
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
