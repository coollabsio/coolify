package domains

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

const clusterApplication = "cluster-application"

// ClusterUser is an application of a cluster that has a host.
type ClusterUser struct {
	Host, Name string
	Place      Place
}

// ClusterUsers are the applications of the clusters of the team that have one of the hosts. except is an application or 0.
func ClusterUsers(ctx context.Context, team int64, hosts []string, except int64) ([]ClusterUser, error) {
	type row struct {
		Team        int64        `db:"team_id"`
		UUID        string       `db:"uuid"`
		Name        string       `db:"name"`
		Domains     *models.JSON `db:"domains"`
		Project     *string      `db:"project"`
		Environment *string      `db:"environment"`
	}
	// A preview and a service of a stack follow the access rules of their parent.
	rows, err := models.Select[row](ctx, `SELECT w.team_id, COALESCE(o.uuid, s.uuid, w.uuid) AS uuid, w.name, w.domains, p.uuid AS project, e.uuid AS environment
FROM node_workloads w
LEFT JOIN node_workloads o ON o.id=w.preview_of_id
LEFT JOIN node_stacks s ON s.id=w.node_stack_id
LEFT JOIN environments e ON e.id=COALESCE(o.environment_id, s.environment_id, w.environment_id)
LEFT JOIN projects p ON p.id=e.project_id
WHERE w.team_id=$1 AND w.id<>$2 AND w.domains IS NOT NULL ORDER BY w.id`, team, except)
	if err != nil {
		return nil, err
	}
	var users []ClusterUser
	for _, r := range rows {
		used, _ := r.Domains.Decode().([]any)
		for _, value := range used {
			if host := strings.ToLower(apiwrite.String(value)); slices.Contains(hosts, host) {
				users = append(users, ClusterUser{host, r.Name, Place{r.Team, phpvalue.OrEmpty(r.Project), phpvalue.OrEmpty(r.Environment), r.UUID}})
			}
		}
	}
	return users, nil
}

// clusterConflicts are the conflicts of domains with the applications of clusters. A cluster has a whole host, so a domain with
// another port or path of the host conflicts too.
func clusterConflicts(ctx context.Context, team int64, wanted []string, describe func(ClusterUser) (*apiwrite.Map, error)) ([]any, error) {
	var hosts []string
	for _, domain := range wanted {
		if name := hostOf(domain); name != "" && !slices.Contains(hosts, name) {
			hosts = append(hosts, name)
		}
	}
	if len(hosts) == 0 {
		return nil, nil
	}
	users, err := ClusterUsers(ctx, team, hosts, 0)
	if err != nil {
		return nil, err
	}
	conflicts := []any{}
	for _, user := range users {
		conflict, err := describe(user)
		if err != nil {
			return nil, err
		}
		conflicts = append(conflicts, conflict)
	}
	return conflicts, nil
}

func (c ClusterUser) message() string {
	return "Domain " + c.Host + " is already in use by cluster application '" + c.Name + "'"
}

// hostOf is domainConflictHost().
func hostOf(domain string) string {
	domain = strings.TrimSpace(domain)
	if domain == "" {
		return ""
	}
	address := domain
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	if parsed, err := url.Parse(address); err == nil && parsed.Hostname() != "" {
		return strings.ToLower(parsed.Hostname())
	}
	return strings.ToLower(domain)
}

// ServerUse tells which application or service on a server, or Coolify itself, has one of the hosts. Another proxy serves them, so one
// host cannot have both. It is empty when the hosts are free.
func ServerUse(u *apiwrite.Unit, team int64, hosts []string, sees func(Place) (bool, error)) (string, error) {
	describe := func(host, kind, name, uuid string, environment int64) (string, error) {
		place, err := placeOf(u, uuid, environment)
		if err != nil {
			return "", err
		}
		if shown, err := sees(place); err != nil || !shown {
			return host + " is already used by another resource in this team.", err
		}
		return host + " is already used by " + kind + " '" + name + "'.", nil
	}
	applications, err := models.ListOwned[models.Application](u.Ctx, team, "id", "true")
	if err != nil {
		return "", err
	}
	for _, app := range applications {
		entries, err := applicationEntries(&apiwrite.Call{Unit: u}, app)
		if err != nil {
			return "", err
		}
		for _, entry := range entries {
			if host := hostOf(entry.domain); slices.Contains(hosts, host) {
				return describe(host, "application", app.Name, app.UUID, app.EnvironmentID)
			}
		}
	}
	parts, err := models.ListOwned[models.ServiceApplication](u.Ctx, team, "id", "service_id IN (SELECT id FROM services WHERE deleted_at IS NULL) AND fqdn<>''")
	if err != nil {
		return "", err
	}
	for _, part := range parts {
		for domain := range strings.SplitSeq(phpvalue.OrEmpty(part.FQDN), ",") {
			host := hostOf(domain)
			if !slices.Contains(hosts, host) {
				continue
			}
			service, err := models.Find[models.Service](u.Ctx, part.ServiceID)
			if err != nil {
				return "", err
			}
			if service != nil {
				return describe(host, "service", service.Name, service.UUID, service.EnvironmentID)
			}
		}
	}
	instance, err := models.Value[models.InstanceSettings, *string](u.Ctx, "fqdn", "id=0")
	if err != nil {
		return "", err
	}
	if host := hostOf(phpvalue.OrEmpty(instance)); slices.Contains(hosts, host) {
		return host + " is already used by this Coolify instance.", nil
	}
	return "", nil
}
