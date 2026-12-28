package compose

import (
	"maps"
	"slices"
)

// ImportEndpoints is importServiceEndpoints() of a service application, for the database migrations.
func ImportEndpoints(s *Service, part *Part) (err error) {
	defer recoverError(&err)
	newServiceParser(s).importEndpoints(part, false)
	return nil
}

// EndpointImages is SPECIFIC_SERVICES: the images with endpoints of their own.
func EndpointImages() []string { return slices.Collect(maps.Keys(endpointImages)) }
