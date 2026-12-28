// Package serverops serves the web pages that operate a server: destinations, proxy, security, certificates, tunnel,
// registries, Docker cleanup and image scans.
package serverops

import (
	"app/internal/webauth"
)

// adminOf is $user->isAdminOfTeam().
func adminOf(c *webauth.Context, team int64) bool {
	membership := c.User.TeamByID(team)
	return membership != nil && membership.Admin()
}
