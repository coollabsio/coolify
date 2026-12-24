// Package webserverops serves the web pages that operate a server: destinations, proxy, security, certificates, tunnel,
// registries, Docker cleanup and image scans.
package webserverops

import (
	"database/sql"

	"app/internal/webauth"
)

// Register adds the routes to the app.
func Register(app *webauth.App) {
	app.Handle("destination.index", destinationIndex)
	app.Handle("destination.show", destinationShow)
	app.Handle("destination.danger", destinationShow)
	app.Handle("destination.resources", destinationResources)
	app.Handle("destination.store", destinationStore)
	app.Handle("destination.update", destinationUpdate)
	app.Handle("destination.destroy", destinationDestroy)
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

// adminOf is $user->isAdminOfTeam().
func adminOf(c *webauth.Context, team int64) bool {
	membership := c.User.TeamByID(team)
	return membership != nil && membership.Admin()
}
