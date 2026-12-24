package apiwriteservices

import (
	"errors"
	"slices"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
)

// NewService is a service to create from a Compose file.
type NewService struct {
	Environment, Server int64
	Destination         *apiwrite.Record
	Compose             string
	Template            *composestore.Template // nil for an own Compose file
	Connect             bool                   // Connect the containers to the network of the destination.
	Name                any                    // nil for the default name
	Attributes          *apiwrite.Map          // The columns that the caller sets before Coolify parses the file.
}

// CreateFromCompose is CreateServiceFromCompose.
func CreateFromCompose(u *apiwrite.Unit, n NewService) (*apiwrite.Record, error) {
	prefix := "service"
	attributes := apiwrite.M("docker_compose_raw", n.Compose, "environment_id", n.Environment, "server_id", n.Server,
		"destination_id", n.Destination.ID(), "destination_type", n.Destination.Model.Class, "service_type", nil, "template_reference_hash", nil)
	if n.Template != nil {
		if n.Template.HasEnvs {
			return nil, errors.New("the environment lines of a service template are not ported")
		}
		prefix = n.Template.Key
		attributes.Set("service_type", prefix)
		attributes.Set("template_reference_hash", compose.Fingerprint(n.Template.Compose))
	}
	attributes.Set("name", prefix+"-"+randomText(10))
	if n.Connect || n.Template != nil && slices.Contains(needsPredefinedNetwork, prefix) {
		attributes.Set("connect_to_docker_network", true)
	}
	service, err := u.Create("service", attributes)
	if err != nil {
		return nil, err
	}
	name := n.Name
	if name == nil {
		name = prefix + "-" + service.UUID()
	}
	if err := service.Set("name", name); err != nil {
		return nil, err
	}
	if err := service.Fill(n.Attributes); err != nil {
		return nil, err
	}
	if err := u.Save(service); err != nil {
		return nil, err
	}
	if _, err := composestore.ParseService(u, service); err != nil {
		return nil, err
	}
	return service, applyPrerequisites(u, service)
}
