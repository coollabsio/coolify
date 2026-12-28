package apipage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
)

// Write answers with a JSON body.
func Write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

// Message answers with {"message": text}.
func Message(w http.ResponseWriter, status int, text string) {
	Write(w, status, map[string]string{"message": text})
}

// Failed is the answer to an unexpected error.
func Failed(w http.ResponseWriter) { Message(w, http.StatusInternalServerError, "Server Error") }

// Reply answers with value, or with the text missing when the error is sql.ErrNoRows.
func Reply(w http.ResponseWriter, value any, err error, missing string) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		Message(w, http.StatusNotFound, missing)
	case err != nil:
		Failed(w)
	default:
		Write(w, http.StatusOK, value)
	}
}
