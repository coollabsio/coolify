package services

import (
	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/webauth"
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
	if err := EnsureAccepted(u, service); err != nil {
		if message, ok := Rejected(err); ok {
			return nil, webauth.Refusal(message)
		}
		return nil, err
	}
	return service, nil
}
