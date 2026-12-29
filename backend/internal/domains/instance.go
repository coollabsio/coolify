package domains

import (
	"database/sql"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/models"
)

// Place is where a resource is.
type Place struct {
	Team                 int64
	Project, Environment string
	Resource             string
}

// Viewer describes the user of a page for the conflicts of a domain.
type Viewer interface {
	// Sees is the gate "view".
	Sees(p Place) (bool, error)
	// Link is the URL of the configuration page of an application or a service.
	Link(kind string, p Place) string
}

// InstanceConflicts is checkDomainUsage(domain: $domain): the resources of all teams that use the domain.
func InstanceConflicts(u *apiwrite.Unit, domain string, viewer Viewer) ([]any, error) {
	c, wanted := &apiwrite.Call{Unit: u}, conflictKey(withoutSlash(domain))
	conflicts := []any{}
	applications, err := models.List[models.Application](u.Ctx, "id", "(fqdn IS NOT NULL OR custom_labels IS NOT NULL OR docker_compose_domains IS NOT NULL)")
	if err != nil {
		return nil, err
	}
	for _, app := range applications {
		entries, err := applicationEntries(c, app)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if conflictKey(entry.domain) != wanted {
				continue
			}
			conflict, err := describe(u, viewer, app.Name, app.UUID, app.EnvironmentID, "application", entry.domain, entry.service)
			if err != nil {
				return nil, err
			}
			conflicts = append(conflicts, conflict)
		}
	}
	parts, err := models.List[models.ServiceApplication](u.Ctx, "id", "fqdn<>'' AND service_id IN (SELECT id FROM services WHERE deleted_at IS NULL)")
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		for domain := range strings.SplitSeq(phpvalue.OrEmpty(part.FQDN), ",") {
			if domain = withoutSlash(domain); domain == "" || conflictKey(domain) != wanted {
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
	return conflicts, nil
}

func describe(u *apiwrite.Unit, viewer Viewer, name, uuid string, environmentID int64, kind, domain, part string) (*apiwrite.Map, error) {
	place := Place{Resource: uuid}
	err := u.Tx.QueryRowContext(u.Ctx, "SELECT p.team_id,p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", environmentID).
		Scan(&place.Team, &place.Project, &place.Environment)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	shown, err := viewer.Sees(place)
	if err != nil {
		return nil, err
	}
	if !shown {
		return hidden(domain, kind), nil
	}
	message := "Domain " + domain + " is already in use by " + kind + " '" + name + "'"
	if php.Truthy(part) {
		message += " (service: " + part + ")"
	}
	conflict := apiwrite.M("domain", domain, "resource_name", name, "resource_link", viewer.Link(kind, place), "resource_type", kind, "message", message)
	if php.Truthy(part) {
		conflict.Set("service_name", part)
	}
	return conflict, nil
}
