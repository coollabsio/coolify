package apiwritedatabases

import "app/internal/apiwrite"

// CheckPublicPort is isPublicPortAlreadyUsed() with its reply, for the databases of a service.
func CheckPublicPort(c *apiwrite.Call, server int64, port any, except int64) error {
	return checkPublicPort(c, server, port, &except)
}
