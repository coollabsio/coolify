package apiwriteservices

import (
	"app/internal/apiwrite"
	"app/internal/composestore"
)

// CreateFromForm is CreateComposeService: the own Compose file of the page to create a resource. The model names the service.
func CreateFromForm(u *apiwrite.Unit, n NewService) (*apiwrite.Record, error) {
	service, err := u.Create("service", apiwrite.M("docker_compose_raw", n.Compose, "environment_id", n.Environment, "server_id", n.Server,
		"destination_id", n.Destination.ID(), "destination_type", n.Destination.Model.Class))
	if err != nil {
		return nil, err
	}
	if _, err := composestore.ParseService(u, service); err != nil {
		return nil, err
	}
	return service, nil
}

// ApplyPrerequisites is applyServiceApplicationPrerequisites().
func ApplyPrerequisites(u *apiwrite.Unit, service *apiwrite.Record) error {
	return applyPrerequisites(u, service)
}
