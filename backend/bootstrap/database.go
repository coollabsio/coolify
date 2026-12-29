package bootstrap

import (
	"database/sql"
	"errors"

	"app/internal/database"
)

func openDB(url string, readOnly bool) (*sql.DB, error) {
	if url == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	return database.Open(url, database.Options{Connections: 8, ReadOnly: readOnly, Settings: map[string]string{"statement_timeout": "5000"}})
}
