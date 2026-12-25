// Package webaccount serves the pages of the account, the team, the git sources, the search and the page shell.
package webaccount

import (
	"database/sql"
	"net/http"

	"app/internal/live"
	"app/internal/webauth"
)

// Jobs are the parts of the program that shared code for background work needs. The program sets it.
var Jobs func(*webauth.Context) *live.Deps

// Register adds the routes whose answers a comparison with PHP proves.
func Register(app *webauth.App) {
	registerShell(app)
	registerTeam(app)
	registerProfile(app)
	registerSources(app)
	registerSubscription(app)
	registerOther(app)
}

func scan(c *webauth.Context, query string, each func(*sql.Rows) error, args ...any) error {
	rows, err := c.App.DB.QueryContext(c, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := each(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// refused is abort(403).
var refused = &webauth.Abort{Status: http.StatusForbidden}
