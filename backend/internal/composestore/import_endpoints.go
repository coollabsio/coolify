package composestore

import (
	"app/internal/apiwrite"
	"app/internal/compose"
)

// ImportEndpoints is $application->importServiceEndpoints() of a service application, for the database migrations.
func ImportEndpoints(u *apiwrite.Unit, service, application *apiwrite.Record) error {
	s, err := LoadService(u, service)
	if err != nil {
		return err
	}
	part := s.Part(application)
	if part == nil {
		return nil
	}
	if err := compose.ImportEndpoints(s.State, part); err != nil {
		return err
	}
	return s.Save()
}
