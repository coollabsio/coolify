package dashboard

import (
	"database/sql"
	"slices"
	"strconv"

	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/internal/workload"
	"app/models"
)

// nodePrefix starts the value of a cluster server in the server filter.
const nodePrefix = "node:"

func withNodes(c *webauth.Context, servers any) (any, error) {
	nodes, err := models.ListOwned[models.Node](c, c.Team.ID, "name", "true")
	if err != nil || len(nodes) == 0 {
		return servers, err
	}
	list, _ := servers.([]inertia.Props)
	if list == nil {
		// The filter is hidden for one v4 server, but not for this server with the servers of a cluster.
		own, err := models.ListOwned[models.Server](c, c.Team.ID, "name", "true")
		if err != nil {
			return nil, err
		}
		if len(own)+len(nodes) < 2 {
			return nil, nil
		}
		list = filterOptions("All servers", nil)
		for _, server := range own {
			list = append(list, option(strconv.FormatInt(server.ID, 10), server.Name))
		}
	}
	for _, node := range nodes {
		list = append(list, option(nodePrefix+node.UUID, node.Name))
	}
	return list, nil
}

// The statuses of an operation and of a build for each choice of the status filter.
var clusterStatuses = map[string][]string{
	"queued":            {clusternode.Queued, clusternode.Dispatched},
	"in_progress":       {clusternode.Running, clusternode.Verifying},
	"finished":          {clusternode.Succeeded},
	"failed":            {clusternode.Failed, clusternode.TimedOut},
	"cancelled-by-user": {clusternode.Cancelled},
}

// clusterTimeline adds the deployments of cluster applications and the builds that no deployment uses. They have no Git source type, so a
// source filter hides them. A build has no server.
func clusterTimeline(args *[]any, search, project, server, source, status string) string {
	statuses := clusterStatuses[status]
	if source != "all" || status != "all" && statuses == nil {
		return ""
	}
	next := func(value any) string {
		*args = append(*args, value)
		return "$" + strconv.Itoa(len(*args))
	}
	from := ` JOIN node_workloads w ON w.id=`
	filter := ` AND w.team_id=$1`
	if project != "all" {
		id, _ := strconv.ParseInt(project, 10, 64)
		filter += ` AND w.environment_id IN (SELECT id FROM environments WHERE project_id=` + next(id) + `)`
	}
	like := ""
	if search != "" {
		like = next("%" + search + "%")
	}
	matches := func(columns ...string) string {
		if like == "" {
			return ""
		}
		text := ""
		for i, column := range columns {
			if i > 0 {
				text += " OR "
			}
			text += column + " ILIKE " + like
		}
		return " AND (" + text + ")"
	}
	in := func(column string) string {
		if statuses == nil {
			return ""
		}
		return " AND " + column + "=ANY(" + next(statuses) + ")"
	}
	query := ""
	if uuid, isNode := cutNode(server); server == "all" || isNode {
		query = ` UNION ALL SELECT 'deployment' AS kind,o.id AS id,o.created_at AS at FROM node_operations o` + from + `o.node_workload_id JOIN nodes n ON n.id=o.node_id
 LEFT JOIN node_builds b ON b.node_workload_revision_id=o.node_workload_revision_id WHERE ` + workload.IsDeployment + filter + in("o.status") + matches("w.name", "n.name", "b.commit_sha")
		if isNode {
			query += " AND n.uuid=" + next(uuid)
		}
	}
	if server == "all" {
		query += ` UNION ALL SELECT 'build' AS kind,b.id AS id,b.created_at AS at FROM node_builds b` + from + `b.node_workload_id
 WHERE NOT EXISTS (SELECT 1 FROM node_operations o WHERE o.node_workload_revision_id=b.node_workload_revision_id AND ` + workload.IsDeployment + `)` +
			filter + in("b.status") + matches("w.name", "b.commit_sha")
	}
	return query
}

func cutNode(server string) (string, bool) {
	if len(server) > len(nodePrefix) && server[:len(nodePrefix)] == nodePrefix {
		return server[len(nodePrefix):], true
	}
	return "", false
}

// timelineRows loads the rows of one page in their order.
func timelineRows(c *webauth.Context, query string, args []any) ([]inertia.Props, error) {
	type entry struct {
		kind string
		id   int64
	}
	var page []entry
	ids := map[string][]int64{}
	if err := webshell.Rows(c, query, func(rows *sql.Rows) error {
		var e entry
		err := rows.Scan(&e.kind, &e.id)
		page, ids[e.kind] = append(page, e), append(ids[e.kind], e.id)
		return err
	}, args...); err != nil {
		return nil, err
	}
	now, found := c.App.Now(), map[entry]inertia.Props{}
	row := func(e entry, key string, url, name, detail any, environment string, server any, label, kind string, spinning bool, created sql.NullTime) {
		found[e] = inertia.P("key", key, "url", url, "applicationName", name, "detail", detail, "environmentPath", environment, "serverName", server, "status", label,
			"statusType", kind, "spinning", spinning, "createdAtTitle", dayDateTime(created), "createdAtHuman", phptime.AgoOrNil(created, now))
	}
	if len(ids["application"]) > 0 {
		if err := webshell.Rows(c, `SELECT q.id,q.deployment_uuid,q.deployment_url,q.application_name,q.pull_request_id,q.server_name,q.status,q.scan_gate_result,q.created_at,
 COALESCE(p.name,''),COALESCE(e.name,'') FROM application_deployment_queues q
 LEFT JOIN applications a ON a.id::text=q.application_id AND a.deleted_at IS NULL LEFT JOIN environments e ON e.id=a.environment_id LEFT JOIN projects p ON p.id=e.project_id
 WHERE q.id=ANY($1)`, func(rows *sql.Rows) error {
			var uuid, status, projectName, environment string
			var link, application, host *string
			var id, request int64
			var gate []byte
			var created sql.NullTime
			if err := rows.Scan(&id, &uuid, &link, &application, &request, &host, &status, &gate, &created, &projectName, &environment); err != nil {
				return err
			}
			var detail any
			if request != 0 {
				detail = "Pull request #" + strconv.FormatInt(request, 10)
			}
			label, kind := deploymentStatus(status, gate)
			row(entry{"application", id}, "deployment-"+uuid, link, application, detail, parents(" / ", projectName, environment), host, label, kind, status == "in_progress", created)
			return nil
		}, ids["application"]); err != nil {
			return nil, err
		}
	}
	for _, source := range []struct{ kind, key, route, param, query string }{
		{"deployment", "cluster-deployment-", "project.cluster-application.deployment.show", "deployment_uuid",
			`SELECT o.id,o.uuid,o.status,o.created_at,n.name,b.commit_sha,w.name,w.uuid,w.pull_request_id,e.name,e.uuid,p.name,p.uuid FROM node_operations o
 JOIN node_workloads w ON w.id=o.node_workload_id LEFT JOIN nodes n ON n.id=o.node_id LEFT JOIN node_builds b ON b.node_workload_revision_id=o.node_workload_revision_id
 LEFT JOIN environments e ON e.id=w.environment_id LEFT JOIN projects p ON p.id=e.project_id WHERE o.id=ANY($1)`},
		{"build", "cluster-build-", "project.cluster-application.build.show", "build_uuid",
			`SELECT b.id,b.uuid,b.status,b.created_at,NULL,b.commit_sha,w.name,w.uuid,w.pull_request_id,e.name,e.uuid,p.name,p.uuid FROM node_builds b
 JOIN node_workloads w ON w.id=b.node_workload_id LEFT JOIN environments e ON e.id=w.environment_id LEFT JOIN projects p ON p.id=e.project_id WHERE b.id=ANY($1)`},
	} {
		if len(ids[source.kind]) == 0 {
			continue
		}
		if err := webshell.Rows(c, source.query, func(rows *sql.Rows) error {
			var id int64
			var uuid, status, name, workloadUUID string
			var created sql.NullTime
			var server, commit, environment, environmentUUID, projectName, projectUUID *string
			var request *int64
			if err := rows.Scan(&id, &uuid, &status, &created, &server, &commit, &name, &workloadUUID, &request, &environment, &environmentUUID, &projectName, &projectUUID); err != nil {
				return err
			}
			var url any
			path := ""
			if projectUUID != nil {
				url = c.Path(source.route, "project_uuid", *projectUUID, "environment_uuid", *environmentUUID, "workload_uuid", workloadUUID, source.param, uuid)
				path = parents(" / ", *projectName, *environment)
			}
			var detail []string
			if request != nil && *request > 0 {
				detail = append(detail, "Pull request #"+strconv.FormatInt(*request, 10))
			}
			if commit != nil && *commit != "" {
				detail = append(detail, "Commit "+(*commit)[:min(8, len(*commit))])
			}
			label, kind := clusternode.DeploymentStatus(status)
			row(entry{source.kind, id}, source.key+uuid, url, name, joined(detail), path, server, label, kind, label == "In progress", created)
			return nil
		}, ids[source.kind]); err != nil {
			return nil, err
		}
	}
	data := []inertia.Props{}
	for _, e := range page {
		if props, ok := found[e]; ok {
			data = append(data, props)
		}
	}
	return slices.Clip(data), nil
}

func joined(parts []string) any {
	if len(parts) == 0 {
		return nil
	}
	return parents(" · ", parts...)
}
