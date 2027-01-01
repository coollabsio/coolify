package places

import (
	"database/sql"
	"strings"

	"app/internal/webauth"
	"app/internal/webshell"
)

var ResourceTables = []string{"applications", "services", "standalone_postgresqls", "standalone_redis", "standalone_keydbs", "standalone_dragonflies",
	"standalone_clickhouses", "standalone_influxdbs", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs", "standalone_sqlites"}

// ClusterApplications limits node_workloads r to the applications and databases that the lists show: not the services of a stack
// and the previews.
const ClusterApplications = "r.node_stack_id IS NULL AND r.preview_of_id IS NULL"

// VisibleResources selects the resources of environments ($1) that the user can see: all when $2 is true, else those of the
// granted projects ($3) and environments ($4) and the granted ones ($5).
var VisibleResources = func() string {
	selects := make([]string, 0, len(ResourceTables))
	for _, table := range ResourceTables {
		application := "NULL::bigint"
		if table == "applications" {
			application = "r.id"
		}
		selects = append(selects, `SELECT r.environment_id,r.destination_type,r.destination_id,`+application+` AS application_id FROM `+table+` r
 JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE e.id=ANY($1) AND r.deleted_at IS NULL AND ($2 OR p.uuid=ANY($3) OR e.uuid=ANY($4) OR r.uuid=ANY($5))`)
	}
	// The servers of a cluster are not in the table servers, so these have no destination.
	selects = append(selects, `SELECT r.environment_id,NULL::text,NULL::bigint,NULL::bigint FROM node_workloads r
 JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE e.id=ANY($1) AND `+ClusterApplications+` AND ($2 OR p.uuid=ANY($3) OR e.uuid=ANY($4) OR r.uuid=ANY($5))`)
	selects = append(selects, `SELECT r.environment_id,NULL::text,NULL::bigint,NULL::bigint FROM node_stacks r
 JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE e.id=ANY($1) AND ($2 OR p.uuid=ANY($3) OR e.uuid=ANY($4) OR r.uuid=ANY($5))`)
	return strings.Join(selects, " UNION ALL ")
}()

// TeamProjects returns the projects of the current team that the user can open.
func TeamProjects(c *webauth.Context, access *webauth.Access, order string) ([]*Project, error) {
	rows, err := c.App.DB.QueryContext(c, `SELECT id,uuid,name,description,COALESCE(icon_path,''),COALESCE(icon_storage_type,''),icon_s3_storage_id,updated_at,created_at
 FROM projects WHERE team_id=$1 ORDER BY `+order, c.Team.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Project{}
	for rows.Next() {
		p := &Project{Servers: []string{}}
		var updated sql.NullTime
		if err := rows.Scan(&p.ID, &p.UUID, &p.Name, &p.Description, &p.Icon.Path, &p.Icon.Storage, &p.Icon.StorageID, &updated, &p.Created); err != nil {
			return nil, err
		}
		p.Icon.Version = updated.Time.Unix()
		if access.OpensProject(p.UUID) {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// LoadEnvironments adds the environments that the user can open, with their number of visible resources.
func LoadEnvironments(c *webauth.Context, access *webauth.Access, projects []*Project, order string) (environments []int64, err error) {
	byID, ids := map[int64]*Project{}, []int64{}
	for _, p := range projects {
		byID[p.ID], ids = p, append(ids, p.ID)
	}
	granted, inEnvironments, resources := access.Scope()
	environments = []int64{}
	err = webshell.Rows(c, `SELECT id,project_id,uuid,name,description FROM environments WHERE project_id=ANY($1) `+order, func(rows *sql.Rows) error {
		var e Environment
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.UUID, &e.Name, &e.Description); err != nil {
			return err
		}
		if p := byID[e.ProjectID]; access.OpensEnvironment(p.UUID, e.UUID) {
			p.Environments, environments = append(p.Environments, e), append(environments, e.ID)
		}
		return nil
	}, ids)
	if err != nil {
		return nil, err
	}
	err = webshell.Rows(c, `SELECT environment_id,count(*) FROM (`+VisibleResources+`) r GROUP BY environment_id`, func(rows *sql.Rows) error {
		var id, count int64
		if err := rows.Scan(&id, &count); err != nil {
			return err
		}
		for _, p := range projects {
			for i := range p.Environments {
				if p.Environments[i].ID == id {
					p.Environments[i].Resources = count
					p.Resources += count
				}
			}
		}
		return nil
	}, environments, access.WholeTeam(), granted, inEnvironments, resources)
	return environments, err
}
