package webshell

import (
	"database/sql"

	"app/internal/apiwrite"
	"app/internal/webauth"
)

// Rows calls each for the rows of a query outside a transaction.
func Rows(c *webauth.Context, query string, each func(*sql.Rows) error, args ...any) error {
	return apiwrite.Each(c, c.App.DB, query, each, args...)
}
