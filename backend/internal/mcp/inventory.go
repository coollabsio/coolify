package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/resourcestatus"
	"app/internal/scopes"
)

// sees is the VisibleThroughAccessGrants scope. A grant on a child also shows its project and environment, which leave
// the later arguments empty.
func (c *call) sees(project, environment, resource string) bool {
	for _, layer := range c.p.Layers {
		if !slices.ContainsFunc(layer, func(grant scopes.Location) bool {
			return grant.Project == project && (environment == "" || grant.Environment == "" || grant.Environment == environment) &&
				(resource == "" || grant.Resource == "" || grant.Resource == resource)
		}) {
			return false
		}
	}
	return true
}

type place struct {
	projectID, environmentID                                   int64
	projectUUID, projectName, environmentUUID, environmentName string
}

// row is an application, a service or a standalone database of the team that the client sees.
type row struct {
	place
	model                                       string // The type of apiwrite.ModelOf.
	kind                                        string // application, service or database.
	kindName                                    string // $model->type(), for example standalone-mysql.
	id                                          int64
	uuid                                        string
	name, description, status, fqdn, repository *string
	replicas                                    []string // The statuses on the additional servers of an application.
	parts                                       []part   // The containers of a service.
	starting                                    bool
}

type part struct {
	Status   string
	Excluded bool
	Removed  bool
}

// state is $model->status.
func (r row) state() string { return r.stateWith(false) }

// listState is the status of a service whose containers were loaded without is_removed_from_compose, so that PHP also
// counts the removed ones.
func (r row) listState() string { return r.stateWith(true) }

func (r row) stateWith(removed bool) string {
	if r.kind != "service" {
		return resourcestatus.DestinationStatus(phpvalue.OrEmpty(r.status), r.replicas)
	}
	if r.starting {
		return "starting:unhealthy"
	}
	var parts []string
	for _, p := range r.parts {
		if p.Removed && !removed {
			continue
		}
		status := p.Status
		if p.Excluded {
			status += ":excluded"
		}
		parts = append(parts, status)
	}
	return resourcestatus.ServiceStatus(parts)
}

// unhealthyStatus is scopeNotHealthyRunning(), for a stored status.
func (r row) unhealthyStatus() bool {
	status := strings.ToLower(phpvalue.OrEmpty(r.status))
	return !strings.HasPrefix(status, "running") || strings.Contains(status, "unhealthy") || strings.Contains(status, "degraded") || strings.Contains(status, "restarting")
}

func looksHealthy(status string) bool {
	status = phpvalue.ASCIILower(status)
	for _, bad := range []string{"unhealthy", "degraded", "exited", "restarting"} {
		if strings.Contains(status, bad) {
			return false
		}
	}
	return strings.HasPrefix(status, "running")
}

var allModels = append([]string{"application", "service"}, apiwrite.Databases...)

func modelsOf(kind string) []string {
	switch kind {
	case "":
		return allModels
	case "database":
		return apiwrite.Databases
	}
	return []string{kind}
}

func kindName(model string) string { return strings.ReplaceAll(model, "_", "-") }

func morph(model string) string { return apiwrite.ModelOf(model).Class }

// inventory reads the resources of the team in the given order. where can use r (the resource), e (its environment) and
// p (its project). Its arguments start at $3.
func (c *call) inventory(models []string, where, order string, args ...any) ([]row, error) {
	var union []string
	for _, model := range models {
		extra := "NULL::text,NULL::text,NULL::bigint"
		status := "status"
		switch model {
		case "application":
			// An address can have a token, which a list must not show and a search must not match.
			extra = `fqdn,regexp_replace(git_repository,'^([a-zA-Z][a-zA-Z0-9+.-]*://)[^/?#\s]+@','\1'),NULL::bigint`
		case "service":
			extra, status = "NULL::text,NULL::text,server_id", "NULL::text"
		}
		if table := clusterTables[model]; table != "" {
			union = append(union, fmt.Sprintf("SELECT %d,'%s',id,uuid,name,description,%s,environment_id,NULL::text,NULL::bigint,NULL::text,NULL::text,NULL::bigint FROM %s",
				len(allModels), clusterModel(model), "database_type", table))
			continue
		}
		union = append(union, fmt.Sprintf("SELECT %d,'%s',id,uuid,name,description,%s,environment_id,destination_type,destination_id,%s FROM %s WHERE deleted_at IS NULL",
			slices.Index(allModels, model), model, status, extra, apiwrite.ModelOf(model).Table))
	}
	if where == "" {
		where = "true"
	}
	rows, err := c.s.DB.QueryContext(c.ctx, `
 SELECT r.model,r.id,r.uuid,r.name,r.description,r.status,r.fqdn,r.git_repository,p.id,p.uuid,p.name,e.id,e.uuid,e.name,
 CASE WHEN r.model='application' THEN (SELECT json_agg(a.status ORDER BY a.id) FROM additional_destinations a JOIN servers s ON s.id=a.server_id
  WHERE a.application_id=r.id AND s.deleted_at IS NULL) END,
 CASE WHEN r.model='service' THEN (SELECT json_agg(json_build_object('status',status,'excluded',COALESCE(exclude_from_status,false),'removed',COALESCE(is_removed_from_compose,false)) ORDER BY pos,id) FROM (
  SELECT 1 AS pos,id,status,exclude_from_status,is_removed_from_compose FROM service_applications WHERE service_id=r.id AND deleted_at IS NULL
  UNION ALL SELECT 2,id,status,exclude_from_status,is_removed_from_compose FROM service_databases WHERE service_id=r.id AND deleted_at IS NULL) x) END,
 COALESCE(r.model='service' AND `+resourcestatus.ServiceStartingUntil+`>$2::timestamp,false)
 FROM (`+strings.Join(union, " UNION ALL ")+`) r(pos,model,id,uuid,name,description,status,environment_id,destination_type,destination_id,fqdn,git_repository,server_id)
 JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND (`+where+`) ORDER BY `+order, append([]any{c.p.TeamID, c.now()}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []row{}
	for rows.Next() {
		var r row
		var replicas, parts []byte
		if err := rows.Scan(&r.model, &r.id, &r.uuid, &r.name, &r.description, &r.status, &r.fqdn, &r.repository, &r.projectID, &r.projectUUID, &r.projectName,
			&r.environmentID, &r.environmentUUID, &r.environmentName, &replicas, &parts, &r.starting); err != nil {
			return nil, err
		}
		if !c.sees(r.projectUUID, r.environmentUUID, r.uuid) {
			continue
		}
		if replicas != nil {
			if err := json.Unmarshal(replicas, &r.replicas); err != nil {
				return nil, err
			}
		}
		if parts != nil {
			if err := json.Unmarshal(parts, &r.parts); err != nil {
				return nil, err
			}
		}
		if r.kind, r.kindName = "database", kindName(r.model); r.model == "application" || r.model == "service" {
			r.kind = r.model
		} else if clusterTables[r.model] != "" {
			r.kind, r.kindName = "cluster", "cluster-application"
			if r.model == "node_stack" {
				r.kindName = "cluster-stack"
			} else if r.status != nil {
				r.kindName = "cluster-database"
			}
			r.status = nil // clusterStatuses sets it. The query has the type of the database here.
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (c *call) now() string {
	u := apiwrite.Unit{Service: c.s.Write}
	return u.Now().Format("2006-01-02 15:04:05")
}

// find is resolveTeamResource(). It returns nil for a resource that the client cannot see.
func (c *call) find(kind, uuid string) (*row, error) {
	list, err := c.inventory(modelsOf(kind), "r.uuid=$3", "r.pos", uuid)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		// Nobody gets the database of the instance.
		if r.model == "standalone_postgresql" && r.id == 0 {
			return nil, nil
		}
		return &r, nil
	}
	return nil, nil
}

// listFilters are the filters of list_applications, list_services and list_databases.
var listFilters = map[string]string{
	"project_uuid":     "p.uuid=$%d",
	"environment_uuid": "e.uuid=$%d",
	"server_uuid": `EXISTS(SELECT 1 FROM servers s WHERE s.team_id=$1 AND s.uuid=$%[1]d AND s.deleted_at IS NULL AND (r.server_id=s.id
  OR r.destination_type='App\Models\StandaloneDocker' AND r.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=s.id)
  OR r.destination_type='App\Models\SwarmDocker' AND r.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=s.id)
  OR r.model='application' AND r.id IN (SELECT application_id FROM additional_destinations WHERE server_id=s.id)))`,
	"name": `strpos(lower(r.name),$%d)>0`,
	"tag":  tagFilter,
}

const tagFilter = `EXISTS(SELECT 1 FROM taggables g JOIN tags t ON t.id=g.tag_id WHERE g.taggable_id=r.id AND t.name=$%d
  AND g.taggable_type='App\Models\'||replace(initcap(replace(r.model,'_',' ')),' ',''))`

// filters reads the text arguments. The second result has the given ones, for the next page.
func (c *call) filters(names ...string) (where string, given fields, args []any, refused string) {
	given = m()
	var parts []string
	for _, name := range names {
		value := c.args.Get(name)
		if value == nil {
			continue
		}
		text, _ := value.(string)
		blank := text == "" || phpvalue.Trim(text) == "" && !strings.HasSuffix(name, "_uuid")
		if blank {
			label := name
			if name == "tag" || name == "name" {
				label += " argument"
			}
			return "", nil, nil, label + " must be a non-empty string."
		}
		given.Set(name, text)
		if listFilters[name] == "" {
			continue
		}
		if name == "name" {
			text = phpvalue.ASCIILower(text)
		}
		args = append(args, text)
		parts = append(parts, fmt.Sprintf(listFilters[name], len(args)+2))
	}
	return strings.Join(parts, " AND "), given, args, ""
}
