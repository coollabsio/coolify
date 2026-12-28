package domains

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/models"
)

// ResourceConflicts is checkDomainUsage(resource: $resource): the resources of the team and the instance itself that use one
// of the domains. except is the application or the part of a service that gets the domains.
func ResourceConflicts(u *apiwrite.Unit, wanted []string, except *apiwrite.Record, team int64, viewer Viewer) ([]any, error) {
	keys := map[string]bool{}
	for _, domain := range wanted {
		keys[conflictKey(withoutSlash(domain))] = true
	}
	conflicts := []any{}
	const inTeam = "(SELECT e.id FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1)"
	applications, err := models.List[models.Application](u.Ctx, "id", "environment_id IN "+inTeam+" AND uuid<>$2", team, except.UUID())
	if err != nil {
		return nil, err
	}
	c := &apiwrite.Call{Unit: u}
	for _, app := range applications {
		entries, err := applicationEntries(c, app)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !keys[conflictKey(entry.domain)] {
				continue
			}
			conflict, err := describe(u, viewer, app.Name, app.UUID, app.EnvironmentID, "application", entry.domain, entry.service)
			if err != nil {
				return nil, err
			}
			conflicts = append(conflicts, conflict)
		}
	}
	parts, err := models.List[models.ServiceApplication](u.Ctx, "id", "fqdn<>'' AND service_id IN (SELECT id FROM services WHERE deleted_at IS NULL AND environment_id IN "+inTeam+") AND uuid<>$2", team, except.UUID())
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		for domain := range strings.SplitSeq(phpvalue.OrEmpty(part.FQDN), ",") {
			if domain = withoutSlash(domain); domain == "" || !keys[conflictKey(domain)] {
				continue
			}
			service, err := models.Lock[models.Service](u.Ctx, part.ServiceID)
			if err != nil {
				return nil, err
			}
			conflict, err := describe(u, viewer, service.Name, service.UUID, service.EnvironmentID, "service", domain, "")
			if err != nil {
				return nil, err
			}
			conflicts = append(conflicts, conflict)
		}
	}
	instance, err := models.Value[models.InstanceSettings, *string](u.Ctx, "fqdn", "id=0")
	if err != nil {
		return nil, err
	}
	if domain := withoutSlash(phpvalue.OrEmpty(instance)); php.Truthy(phpvalue.OrEmpty(instance)) && keys[conflictKey(domain)] {
		conflicts = append(conflicts, apiwrite.M("domain", domain, "resource_name", "Coolify Instance", "resource_link", "#", "resource_type", "instance",
			"message", "Domain "+domain+" is already in use by this Coolify instance"))
	}
	return conflicts, nil
}

// Of are the domains of an application, also of the services of its Compose file, for ResourceConflicts.
func Of(u *apiwrite.Unit, app *apiwrite.Record) ([]string, error) {
	entries, err := applicationEntries(&apiwrite.Call{Unit: u}, &models.Application{
		ID: app.ID(), BuildPack: app.Text("build_pack"), CustomLabels: new(app.Text("custom_labels")),
		FQDN: new(app.Text("fqdn")), DockerComposeDomains: new(app.Text("docker_compose_domains")),
	})
	urls := []string{}
	for _, entry := range entries {
		urls = append(urls, entry.domain)
	}
	return urls, err
}
