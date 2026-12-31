package search

import (
	"database/sql"
	"slices"
	"strings"

	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
)

// clusterPageDef is one entry of App\Support\ClusterSearchItems::PAGES.
type clusterPageDef struct {
	key, label, route, keywords string
	when, requires              string
}

type clusterPageGroup struct {
	kind, parent string
	params       []string // name and value pairs of the parent route
	pages        []clusterPageDef
}

var clusterPageGroups = []clusterPageGroup{
	{
		kind: "cluster-application", parent: "project.cluster-application.show",
		params: []string{"project_uuid", "p", "environment_uuid", "e", "workload_uuid", "w"},
		pages: []clusterPageDef{
			{"domains", "Domains", "project.cluster-application.domains", "fqdn urls https", "application", ""},
			{"ports", "Published Ports", "project.cluster-application.ports", "tcp udp publish", "", ""},
			{"environment-variables", "Environment Variables", "project.cluster-application.environment-variables", "env secrets", "", ""},
			{"storage", "Persistent Storage", "project.cluster-application.storage", "volumes files", "", ""},
			{"healthcheck", "Healthcheck", "project.cluster-application.healthcheck", "health check", "", ""},
			{"logs", "Runtime Logs", "project.cluster-application.logs", "container logs", "", ""},
			{"deployments", "Deployment Logs", "project.cluster-application.deployments", "deployments builds", "", ""},
			{"terminal", "Terminal", "project.cluster-application.terminal", "shell console", "", "terminal"},
			{"files", "Files", "project.cluster-application.files", "file browser upload download edit", "", "terminal"},
			{"servers", "Scaling", "project.cluster-application.servers", "replicas nodes placement sticky sessions", "application", ""},
			{"previews", "Previews", "project.cluster-application.previews", "pull requests preview deployments", "previews", ""},
			{"scheduled-tasks", "Scheduled Tasks", "project.cluster-application.scheduled-tasks", "cron jobs", "", ""},
			{"webhooks", "Webhooks", "project.cluster-application.webhooks", "deploy webhook git", "", ""},
			{"backups", "Backups", "project.cluster-application.backups", "volume backups restore", "volumes", ""},
			{"resource-limits", "Resource Limits", "project.cluster-application.resource-limits", "cpu memory", "", ""},
			{"danger", "Danger Zone", "project.cluster-application.danger", "delete remove", "", "delete"},
		},
	},
	{
		kind: "cluster", parent: "node-cluster.show",
		params: []string{"cluster_uuid", "c"},
		pages: []clusterPageDef{
			{"advanced", "Advanced", "node-cluster.advanced", "pressure thresholds", "", ""},
			{"resources", "Resources", "node-cluster.resources", "applications workloads usage", "", ""},
			{"nodes", "Servers", "node-cluster.nodes", "nodes members ingress", "", ""},
			{"firewall", "Firewall", "node-cluster.firewall", "rules ports", "", ""},
			{"delete", "Danger Zone", "node-cluster.delete", "delete remove", "", "admin"},
		},
	},
	{
		kind: "cluster-server", parent: "node.show",
		params: []string{"node_uuid", "n"},
		pages: []clusterPageDef{
			{"internal-dns", "Internal DNS", "node.internal-dns", "dns names", "", ""},
			{"sentinel", "Sentinel", "node.sentinel", "agent version", "", ""},
			{"workloads", "Applications", "node.workloads", "workloads", "", ""},
			{"containers", "Containers", "node.containers", "podman", "", ""},
			{"terminal", "Terminal", "node.command", "shell console", "", "terminal"},
			{"metrics", "Metrics", "node.metrics", "cpu memory disk", "", ""},
			{"activity", "Activity", "node.activity", "operations events", "", ""},
			{"logs", "Logs", "node.logs", "sentinel logs", "", "admin"},
			{"danger", "Danger Zone", "node.danger", "delete remove", "", "admin"},
		},
	},
}

var clusterTypes = []string{"cluster-application", "cluster-stack", "cluster", "cluster-server"}

func isClusterType(kind string) bool { return slices.Contains(clusterTypes, kind) }

// clusterPageRegistry is ClusterSearchItems::pageRegistry() without the pages that Go does not serve.
func clusterPageRegistry(c *webauth.Context) inertia.Props {
	out := inertia.Props{}
	for _, group := range clusterPageGroups {
		parent := c.Path(group.parent, group.params...)
		pages := inertia.Props{}
		for _, page := range group.pages {
			if !c.App.Serves(page.route) {
				continue
			}
			path := strings.TrimPrefix(c.Path(page.route, group.params...), parent)
			pages = append(pages, inertia.Prop{Name: page.key, Value: inertia.P("label", page.label, "keywords", page.keywords, "path", path)})
		}
		out = append(out, inertia.Prop{Name: group.kind, Value: pages})
	}
	return out
}

func clusterPageKeys(c *webauth.Context, kind string, conditions map[string]bool) []string {
	out := []string{}
	for _, group := range clusterPageGroups {
		if group.kind != kind {
			continue
		}
		for _, page := range group.pages {
			if !c.App.Serves(page.route) || page.when != "" && !conditions[page.when] {
				continue
			}
			out = append(out, page.key)
		}
	}
	return out
}

func servedPageDefs(c *webauth.Context) map[string]map[string]clusterPageDef {
	out := map[string]map[string]clusterPageDef{}
	for _, group := range clusterPageGroups {
		for _, page := range group.pages {
			if !c.App.Serves(page.route) {
				continue
			}
			if out[group.kind] == nil {
				out[group.kind] = map[string]clusterPageDef{}
			}
			out[group.kind][page.key] = page
		}
	}
	return out
}

func lowerFiltered(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if phpvalue.Truthy(part) {
			kept = append(kept, part)
		}
	}
	return phpvalue.ASCIILower(strings.Join(kept, " "))
}

func buildsFromGit(source string) bool {
	return source == "dockerfile" || source == "railpack" || source == "static"
}

// searchClusters is ClusterSearchItems::resources().
func searchClusters(c *webauth.Context, access *webauth.Access, items *phpserialize.Value) error {
	if err := searchClusterWorkloads(c, access, items); err != nil {
		return err
	}
	if err := searchClusterStacks(c, access, items); err != nil {
		return err
	}
	if !access.WholeTeam() {
		return nil
	}
	if err := searchNodeClusters(c, items); err != nil {
		return err
	}
	return searchNodes(c, items)
}

func searchClusterWorkloads(c *webauth.Context, access *webauth.Access, items *phpserialize.Value) error {
	return webshell.Rows(c, `SELECT w.id,w.uuid,w.name,w.description,p.uuid,p.name,e.uuid,e.name,
 w.node_stack_id,w.database_type,w.source_type,w.git_repository,w.docker_registry_image_name,
 (SELECT v.image FROM node_workload_revisions v WHERE v.node_workload_id=w.id ORDER BY v.id DESC LIMIT 1),
 EXISTS(SELECT 1 FROM node_volumes v WHERE v.node_workload_id=w.id AND v.detached_at IS NULL)
 FROM node_workloads w JOIN environments e ON e.id=w.environment_id JOIN projects p ON p.id=e.project_id
 WHERE w.team_id=$1 AND w.preview_of_id IS NULL AND w.environment_id IS NOT NULL
 AND ($2 OR p.uuid=ANY($3) OR e.uuid=ANY($4) OR w.uuid=ANY($5) OR w.node_stack_id IN (SELECT id FROM node_stacks WHERE uuid=ANY($5)))
 ORDER BY w.name,w.id`, func(rows *sql.Rows) error {
		var id int64
		var uuid, name, projectUUID, projectName, environmentUUID, environmentName, sourceType string
		var description, databaseType, gitRepository, registryImage, revisionImage *string
		var stackID *int64
		var hasVolumes bool
		if err := rows.Scan(&id, &uuid, &name, &description, &projectUUID, &projectName, &environmentUUID, &environmentName,
			&stackID, &databaseType, &sourceType, &gitRepository, &registryImage, &revisionImage, &hasVolumes); err != nil {
			return err
		}
		isDatabase := databaseType != nil && phpvalue.Filled(*databaseType)
		var image *string
		if revisionImage != nil {
			image = revisionImage
		} else {
			image = registryImage
		}
		var shown *string
		switch {
		case description != nil && phpvalue.Truthy(*description):
			shown = description
		case gitRepository != nil:
			shown = gitRepository
		case image != nil:
			shown = image
		}
		badge := "Cluster application"
		if stackID != nil {
			badge = "Stack service"
		} else if isDatabase {
			badge = "Cluster database"
		}
		pages := clusterPageKeys(c, "cluster-application", map[string]bool{
			"application": !isDatabase,
			"previews":    buildsFromGit(sourceType) && !isDatabase && stackID == nil,
			"volumes":     hasVolumes,
		})
		items.Append(found(id, name, "cluster-application",
			"badge", badge, "uuid", uuid, "description", shown,
			"link", c.RouteURL("project.cluster-application.show", "project_uuid", projectUUID, "environment_uuid", environmentUUID, "workload_uuid", uuid),
			"project", projectName, "environment", environmentName,
			"search_text", lowerFiltered(name, uuid, phpvalue.OrEmpty(description), phpvalue.OrEmpty(image), phpvalue.OrEmpty(gitRepository),
				phpvalue.OrEmpty(databaseType), badge, "cluster application applications"),
			"pages", pages))
		return nil
	}, visibleArgs(c, access)...)
}

func searchClusterStacks(c *webauth.Context, access *webauth.Access, items *phpserialize.Value) error {
	return webshell.Rows(c, `SELECT s.id,s.uuid,s.name,s.template,s.git_repository,p.uuid,p.name,e.uuid,e.name,k.name
 FROM node_stacks s JOIN environments e ON e.id=s.environment_id JOIN projects p ON p.id=e.project_id
 LEFT JOIN node_clusters k ON k.id=s.node_cluster_id
 WHERE s.team_id=$1 AND s.environment_id IS NOT NULL
 AND ($2 OR p.uuid=ANY($3) OR e.uuid=ANY($4) OR s.uuid=ANY($5))
 ORDER BY s.name,s.id`, func(rows *sql.Rows) error {
		var id int64
		var uuid, name, projectUUID, projectName, environmentUUID, environmentName string
		var template, gitRepository, clusterName *string
		if err := rows.Scan(&id, &uuid, &name, &template, &gitRepository, &projectUUID, &projectName, &environmentUUID, &environmentName, &clusterName); err != nil {
			return err
		}
		items.Append(found(id, name, "cluster-stack",
			"badge", "Cluster stack", "uuid", uuid, "description", clusterName,
			"link", c.RouteURL("project.cluster-stack.show", "project_uuid", projectUUID, "environment_uuid", environmentUUID, "stack_uuid", uuid),
			"project", projectName, "environment", environmentName,
			"search_text", lowerFiltered(name, uuid, phpvalue.OrEmpty(template), phpvalue.OrEmpty(gitRepository), "cluster stack stacks compose service services")))
		return nil
	}, visibleArgs(c, access)...)
}

func searchNodeClusters(c *webauth.Context, items *phpserialize.Value) error {
	return webshell.Rows(c, `SELECT id,uuid,name,description,cidr FROM node_clusters WHERE team_id=$1 ORDER BY name,id`, func(rows *sql.Rows) error {
		var id int64
		var uuid, name, cidr string
		var description *string
		if err := rows.Scan(&id, &uuid, &name, &description, &cidr); err != nil {
			return err
		}
		items.Append(found(id, name, "cluster",
			"badge", "Cluster", "uuid", uuid, "description", description,
			"link", c.RouteURL("node-cluster.show", "cluster_uuid", uuid), "project", nil, "environment", nil,
			"search_text", phpvalue.ASCIILower(name+" "+phpvalue.OrEmpty(description)+" "+cidr+" cluster clusters"),
			"pages", clusterPageKeys(c, "cluster", nil)))
		return nil
	}, c.Team.ID)
}

func searchNodes(c *webauth.Context, items *phpserialize.Value) error {
	return webshell.Rows(c, `SELECT n.id,n.uuid,n.name,n.description,n.ip,k.name FROM nodes n
 LEFT JOIN node_clusters k ON k.id=n.node_cluster_id WHERE n.team_id=$1 ORDER BY n.name,n.id`, func(rows *sql.Rows) error {
		var id int64
		var uuid, name, ip string
		var description, clusterName *string
		if err := rows.Scan(&id, &uuid, &name, &description, &ip, &clusterName); err != nil {
			return err
		}
		shown := clusterName
		if description != nil && phpvalue.Truthy(*description) {
			shown = description
		}
		items.Append(found(id, name, "cluster-server",
			"badge", "Cluster server", "uuid", uuid, "description", shown,
			"link", c.RouteURL("node.show", "node_uuid", uuid), "project", nil, "environment", nil,
			"search_text", lowerFiltered(name, ip, phpvalue.OrEmpty(description), phpvalue.OrEmpty(clusterName), "cluster server servers node nodes"),
			"pages", clusterPageKeys(c, "cluster-server", nil)))
		return nil
	}, c.Team.ID)
}

// visibleTo is ClusterSearchItems::visibleTo(): it drops cluster entries while Nodes are off and the pages that the
// user may not open, also for entries from the cache.
func visibleTo(c *webauth.Context, access *webauth.Access, items *phpserialize.Value, nodesEnabled bool) (*phpserialize.Value, error) {
	out := phpserialize.List()
	if items == nil {
		return out, nil
	}
	defs := map[string]map[string]clusterPageDef{}
	if nodesEnabled {
		defs = servedPageDefs(c)
	}
	deleteIDs := []int64{}
	if nodesEnabled {
		for _, entry := range items.Items() {
			item := entry.Value
			kind, _ := item.Get("type").Str()
			if kind != "cluster-application" {
				continue
			}
			pages := item.Get("pages")
			if pages == nil || pages.Kind() != phpserialize.Array {
				continue
			}
			for _, pageEntry := range pages.Items() {
				key, _ := pageEntry.Value.Str()
				if page, ok := defs[kind][key]; ok && page.requires == "delete" {
					if id, ok := item.Get("id").Integer(); ok {
						deleteIDs = append(deleteIDs, id)
					}
					break
				}
			}
		}
	}
	deletable := map[int64]bool{}
	if len(deleteIDs) > 0 {
		var err error
		deletable, err = deletableWorkloads(c, access, deleteIDs)
		if err != nil {
			return nil, err
		}
	}
	admin := c.Team != nil && c.Team.Admin()
	for _, entry := range items.Items() {
		item := entry.Value
		kind, _ := item.Get("type").Str()
		if !nodesEnabled && isClusterType(kind) {
			continue
		}
		if isClusterType(kind) {
			if pages := item.Get("pages"); pages != nil && pages.Kind() == phpserialize.Array {
				id, _ := item.Get("id").Integer()
				kept := phpserialize.List()
				for _, pageEntry := range pages.Items() {
					key, ok := pageEntry.Value.Str()
					if !ok {
						continue
					}
					page, served := defs[kind][key]
					if !served {
						continue
					}
					switch page.requires {
					case "delete":
						if !deletable[id] {
							continue
						}
					case "terminal", "admin":
						if !admin {
							continue
						}
					}
					kept.Append(phpserialize.Text(key))
				}
				item.Set("pages", kept)
			}
		}
		out.Append(item)
	}
	return out, nil
}

func deletableWorkloads(c *webauth.Context, access *webauth.Access, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	err := webshell.Rows(c, `SELECT w.id,COALESCE(p.uuid,''),COALESCE(e.uuid,''),
 COALESCE(CASE WHEN w.node_stack_id IS NOT NULL THEN s.uuid ELSE w.uuid END,'')
 FROM node_workloads w LEFT JOIN node_stacks s ON s.id=w.node_stack_id
 LEFT JOIN environments e ON e.id=CASE WHEN w.node_stack_id IS NOT NULL THEN s.environment_id ELSE w.environment_id END
 LEFT JOIN projects p ON p.id=e.project_id WHERE w.team_id=$1 AND w.id=ANY($2)`, func(rows *sql.Rows) error {
		var id int64
		var project, environment, resource string
		if err := rows.Scan(&id, &project, &environment, &resource); err != nil {
			return err
		}
		if resource == "" {
			return nil
		}
		if project == "" {
			out[id] = access.Allows(clusternode.Delete, "", "", "")
		} else {
			out[id] = access.Allows(clusternode.Delete, project, environment, resource)
		}
		return nil
	}, c.Team.ID, ids)
	return out, err
}
