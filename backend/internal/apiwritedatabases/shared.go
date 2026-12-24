package apiwritedatabases

import "app/internal/apiwrite"

// CheckPublicPort is isPublicPortAlreadyUsed() with its reply, for the databases of a service.
func CheckPublicPort(c *apiwrite.Call, server int64, port any, except int64) error {
	return checkPublicPort(c, server, port, &except)
}

// CreateStandalone is create_standalone_<engine>(), where kind is for example "postgresql".
func CreateStandalone(u *apiwrite.Unit, kind string, environment int64, destination *apiwrite.Record) (*apiwrite.Record, error) {
	return engineNamed(kind).create(u, environment, destination, apiwrite.M())
}
