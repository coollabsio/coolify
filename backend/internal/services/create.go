package services

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/models"

	"go.laravel.com/str"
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
		prefix = n.Template.Key
		attributes.Set("service_type", prefix)
		attributes.Set("template_reference_hash", compose.Fingerprint(n.Template.Compose))
	}
	attributes.Set("name", prefix+"-"+str.Random(10))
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
	if n.Template != nil {
		if err := addTemplateVariables(u, service, n.Template.Envs); err != nil {
			return nil, err
		}
	}
	if _, err := composestore.ParseService(u, service); err != nil {
		return nil, err
	}
	created, err := models.Of[models.Service](service)
	if err != nil {
		return nil, err
	}
	return service, ApplyPrerequisites(u, created)
}

// addTemplateVariables saves the "KEY=value" lines of a template. A value such as $SERVICE_PASSWORD_64_ADMIN is a new secret.
func addTemplateVariables(u *apiwrite.Unit, service *apiwrite.Record, lines []string) error {
	if len(lines) == 0 {
		return nil
	}
	owner, err := envvars.OwnerOf(u, service)
	if err != nil {
		return err
	}
	for _, line := range lines {
		key, text, found := strings.Cut(line, "=")
		if !found {
			text = line
		}
		var value any = text
		if _, command, magic := strings.Cut(text, "SERVICE_"); magic {
			if i := strings.LastIndex(command, "_"); i >= 0 {
				command = command[:i]
			}
			// A token needs the variables of the lines before it.
			stored, err := composestore.LoadService(u, service)
			if err != nil {
				return err
			}
			secret, err := stored.State.Generate(key, command)
			if err != nil {
				return err
			}
			if value = nil; secret != nil {
				value = *secret
			}
		}
		if _, err := owner.UpdateOrCreate(strings.TrimSpace(key), false, apiwrite.M("value", value, "is_preview", false)); err != nil {
			return err
		}
	}
	return nil
}

var (
	needsPredefinedNetwork = []string{"pgadmin", "databasus", "redis-insight"}
	withoutGzip            = map[string][]string{"beszel": {"beszel"}}
	withoutStripPrefix     = map[string][]string{"appwrite": {"appwrite", "appwrite-console", "appwrite-realtime"}, "rybbit": {"rybbit_backend"}}
)

// ApplyPrerequisites is applyServiceApplicationPrerequisites(). Older services can lack a template key.
func ApplyPrerequisites(u *apiwrite.Unit, service *models.Service) error {
	name := phpvalue.OrEmpty(service.ServiceType)
	if apiwrite.Blank(name) {
		name = service.Name
		if i := strings.LastIndex(name, "-"); i >= 0 {
			name = name[:i]
		}
	}
	for field, names := range map[string][]string{"is_gzip_enabled": withoutGzip[name], "is_stripprefix_enabled": withoutStripPrefix[name]} {
		for _, name := range names {
			part, err := models.Load[models.ServiceApplication](u.Ctx, "service_id=$1 AND name=$2", service.ID, name)
			if err != nil {
				return err
			}
			if part == nil {
				continue
			}
			if err := models.Update(u.Ctx, part, apiwrite.M(field, false)); err != nil {
				return err
			}
		}
	}
	return nil
}
