package apiwritedatabases

import "app/internal/apiwrite"

// CheckPublicPort is isPublicPortAlreadyUsed() with its reply, for the databases of a service.
func CheckPublicPort(c *apiwrite.Call, server int64, port any, except int64) error {
	return checkPublicPort(c, server, port, &except)
}

// CreateWithDefaults is create_standalone_<engine>() without more fields. kind is for example "postgresql".
func CreateWithDefaults(u *apiwrite.Unit, kind string, environment int64, destination *apiwrite.Record) (*apiwrite.Record, error) {
	return engineNamed(kind).create(u, environment, destination, apiwrite.M())
}
