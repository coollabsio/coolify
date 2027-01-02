package bootstrap

import (
	"errors"

	"app/internal/database"
	"app/internal/sqltext"
)

func openDB(url string, readOnly bool) (*sqltext.DB, error) {
	if url == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	return database.Open(url, database.Options{Connections: 8, ReadOnly: readOnly, Settings: map[string]string{"statement_timeout": "5000"}})
}
