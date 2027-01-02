package mcp

import (
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/sqltext"
)

func init() {
	register("list_applications", "read", listApplications)
	register("list_services", "read", listServices)
	register("list_databases", "read", listDatabases)
	register("list_resources", "read", listResources)
	register("get_environment", "read", getEnvironment)
	register("search_resources", "read", searchResources)
	register("list_unhealthy_resources", "read", listUnhealthy)
	register("get_infrastructure_overview", "read", func(c *call) (*response, error) {
		data, err := c.overview()
		if err != nil {
			return nil, err
		}
		return c.success(c.respond(data, nil, nil))
	})
}

// listed shows one page of the rows.
func (c *call) listed(rows []row, given fields, item func(row) fields) (*response, error) {
	p := c.page()
	return c.success(c.respond(mapRows(slicePage(p, rows), item), nil, c.pagination(p, len(rows), given)))
}

func mapRows(rows []row, item func(row) fields) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = item(r)
	}
	return out
}

func (c *call) keepStatus(rows []row, needle string, state func(row) string) []row {
	if c.args.Get("status") == nil {
		return rows
	}
	return slices.DeleteFunc(rows, func(r row) bool { return !strings.Contains(phpvalue.ASCIILower(state(r)), needle) })
}

func listApplications(c *call) (*response, error) {
	where, given, args, refused := c.filters("tag", "project_uuid", "environment_uuid", "server_uuid", "status", "name")
	if refused != "" {
		return c.fail(refused)
	}
	rows, err := c.inventory([]string{"application"}, where, "r.name,r.id", args...)
	if err != nil {
		return nil, err
	}
	rows = c.keepStatus(rows, phpvalue.ASCIILower(apiwrite.String(c.args.Get("status"))), func(r row) string {
		if len(r.replicas) == 0 {
			return phpvalue.OrEmpty(r.status)
		}
		return r.state()
	})
	return c.listed(rows, given, func(r row) fields {
		return m("uuid", r.uuid, "name", phpvalue.Nullable(r.name), "status", r.state(), "fqdn", phpvalue.Nullable(r.fqdn), "git_repository", phpvalue.Nullable(r.repository), "project_uuid", r.projectUUID,
			"project_name", r.projectName, "environment_name", r.environmentName, "environment_uuid", r.environmentUUID)
	})
}

func listServices(c *call) (*response, error) {
	where, given, args, refused := c.filters("project_uuid", "environment_uuid", "server_uuid", "status", "name")
	if refused != "" {
		return c.fail(refused)
	}
	rows, err := c.inventory([]string{"service"}, where, "r.name,r.id", args...)
	if err != nil {
		return nil, err
	}
	rows = c.keepStatus(rows, strings.ToLower(phpvalue.Trim(apiwrite.String(c.args.Get("status")))), row.state)
	return c.listed(rows, given, func(r row) fields {
		return m("uuid", r.uuid, "name", phpvalue.Nullable(r.name), "status", r.state(), "project_uuid", r.projectUUID, "project_name", r.projectName,
			"environment_name", r.environmentName, "environment_uuid", r.environmentUUID)
	})
}

func listDatabases(c *call) (*response, error) {
	where, given, args, refused := c.filters("project_uuid", "environment_uuid", "server_uuid", "status", "name")
	if refused != "" {
		return c.fail(refused)
	}
	rows, err := c.inventory(apiwrite.Databases, where, "r.name,r.uuid", args...)
	if err != nil {
		return nil, err
	}
	rows = c.keepStatus(rows, phpvalue.ASCIILower(apiwrite.String(c.args.Get("status"))), func(r row) string { return phpvalue.OrEmpty(r.status) })
	return c.listed(rows, given, summaryOf)
}

func summaryOf(r row) fields {
	status := phpvalue.Nullable(r.status)
	if r.kind == "service" {
		status = r.listState()
	}
	return m("uuid", r.uuid, "name", phpvalue.Nullable(r.name), "status", status, "type", r.kindName, "project_uuid", r.projectUUID, "project_name", r.projectName)
}

func listResources(c *call) (*response, error) {
	kind, _ := c.args.Get("type").(string)
	if c.args.Get("type") != nil && !slices.Contains([]string{"application", "service", "database"}, kind) {
		return c.fail("type must be one of: application, service, database.")
	}
	where, given, args, refused := c.filters("project_uuid", "tag")
	if refused != "" {
		return c.fail(refused)
	}
	extra := m()
	if kind != "" {
		extra.Set("type", kind)
	}
	for _, key := range given.Keys() {
		extra.Set(key, given.Get(key))
	}
	rows, err := c.inventory(modelsOf(kind), where, "r.name,r.pos,r.id", args...)
	if err != nil {
		return nil, err
	}
	return c.listed(rows, extra, func(r row) fields {
		s := summaryOf(r)
		return m("uuid", s.Get("uuid"), "name", s.Get("name"), "type", s.Get("type"), "status", s.Get("status"), "project_uuid", s.Get("project_uuid"), "project_name", s.Get("project_name"))
	})
}

func getEnvironment(c *call) (*response, error) {
	projectUUID, refused, err := c.uuidOf("project_uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	key, refused, err := c.uuidOf("environment_name_or_uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	project, err := c.one("SELECT id,name FROM projects WHERE team_id=$1 AND uuid=$2", c.p.TeamID, projectUUID)
	if err != nil {
		return nil, err
	}
	if project == nil || !c.sees(projectUUID, "", "") {
		return c.missing("Project", projectUUID)
	}
	// The UUID wins: a user can name an environment after the UUID of another one.
	found, err := c.query("SELECT uuid,name FROM environments WHERE project_id=$1 AND (uuid=$2 OR name=$2) ORDER BY uuid=$2 DESC,id", project.Get("id"), key)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(found, func(item any) bool { return c.sees(projectUUID, item.(fields).Get("uuid").(string), "") })
	if i < 0 {
		return c.missing("Environment", key)
	}
	environment := found[i].(fields)
	uuid := environment.Get("uuid").(string)
	size := 50
	if value := c.args.Get("sample_per_type"); value != nil {
		size = int(max(1, min(100, intOf(value))))
	}
	rows, err := c.inventory(allModels, "e.uuid=$3", "r.name,r.pos,r.id", uuid)
	if err != nil {
		return nil, err
	}
	of := map[string][]row{}
	for _, r := range rows {
		of[r.kind] = append(of[r.kind], r)
	}
	slices.SortStableFunc(of["database"], func(a, b row) int { return slices.Index(allModels, a.model) - slices.Index(allModels, b.model) })
	slices.SortStableFunc(of["database"], func(a, b row) int {
		return phpvalue.CompareNatural(strings.ToLower(phpvalue.OrEmpty(a.name)), strings.ToLower(phpvalue.OrEmpty(b.name)))
	})
	counts, truncated, next := m(), m(), []any{}
	for _, kind := range []string{"application", "service", "database"} {
		counts.Set(kind+"s", len(of[kind]))
		truncated.Set(kind+"s", len(of[kind]) > size)
		if len(of[kind]) > size {
			next = append(next, suggest("list_"+kind+"s", m("environment_uuid", uuid), "Full "+kind+" list for this environment"))
			of[kind] = of[kind][:size]
		}
	}
	base := func(r row) fields { return m("uuid", r.uuid, "name", phpvalue.Nullable(r.name), "status", r.state()) }
	return c.success(c.respond(m("uuid", uuid, "name", environment.Get("name"), "project", m("uuid", projectUUID, "name", project.Get("name")),
		"sample_per_type", size, "counts", counts, "truncated", truncated,
		"applications", mapRows(of["application"], func(r row) fields {
			item := base(r)
			item.Set("fqdn", phpvalue.Nullable(r.fqdn))
			return item
		}), "services", mapRows(of["service"], base),
		"databases", mapRows(of["database"], func(r row) fields {
			item := base(r)
			item.Set("type", r.kindName)
			return item
		}), "next_tools", next), nil, nil), "resource_uuid", uuid)
}

func searchResources(c *call) (*response, error) {
	query, _ := c.args.Get("query").(string)
	needle := phpvalue.Trim(query)
	if needle == "" {
		return c.fail("query argument is required.")
	}
	if utf8.RuneCountInString(query) > 255 {
		return c.fail("query must not exceed 255 characters.")
	}
	size := 25
	if value := c.args.Get("limit"); value != nil {
		size = int(max(1, min(50, intOf(value))))
	}
	types := []string{"application", "service", "database", "server", "project"}
	if value := c.args.Get("types"); value != nil {
		var asked []string
		switch v := value.(type) {
		case string:
			for _, name := range strings.Split(v, ",") {
				asked = append(asked, phpvalue.Trim(name))
			}
		case []any:
			for _, name := range v {
				asked = append(asked, apiwrite.String(name))
			}
		case fields:
			for _, key := range v.Keys() {
				asked = append(asked, apiwrite.String(v.Get(key)))
			}
		default:
			return c.fail("types must be a comma-separated string or omitted.")
		}
		if types = slices.DeleteFunc(types, func(name string) bool { return !slices.Contains(asked, name) }); len(types) == 0 {
			return c.fail("types must include application, service, database, server, and/or project.")
		}
	}
	like := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(needle)) + "%"
	// Projects and inventory apply access grants after the query. Servers apply them in SQL.
	limit := sqltext.SQL("")
	if c.wholeTeam() {
		limit = " LIMIT " + sqltext.Int(size)
	}
	results := []any{}
	add := func(rows []any) { results = append(results, rows[:min(size, len(rows))]...) }
	if slices.Contains(types, "project") {
		rows, err := c.query(`SELECT 'project' AS type,uuid,name,'name_or_uuid' AS match FROM projects WHERE team_id=$1
 AND (lower(name) LIKE $2 ESCAPE '!' OR uuid=$3 OR lower(COALESCE(description,'')) LIKE $2 ESCAPE '!') ORDER BY id`+limit, c.p.TeamID, like, needle)
		if err != nil {
			return nil, err
		}
		add(slices.DeleteFunc(rows, func(item any) bool { return !c.sees(item.(fields).Get("uuid").(string), "", "") }))
	}
	if slices.Contains(types, "server") {
		rows, err := c.query(`SELECT 'server' AS type,s.uuid,s.name,s.ip,'name_ip_or_uuid' AS match FROM servers s WHERE `+serverFilter+`
 AND (lower(s.name) LIKE $3 ESCAPE '!' OR s.uuid=$4 OR lower(s.ip) LIKE $3 ESCAPE '!') ORDER BY s.id LIMIT $5`, c.p.TeamID, c.serverUUIDs(), like, needle, size)
		if err != nil {
			return nil, err
		}
		add(rows)
	}
	matching := func(models []string, more, order sqltext.SQL, item func(row) fields) error {
		rows, err := c.inventory(models, "lower(r.name) LIKE $3 ESCAPE '!' OR r.uuid=$4"+more, order+limit, like, needle)
		if err == nil {
			add(mapRows(rows, item))
		}
		return err
	}
	if slices.Contains(types, "application") {
		if err := matching([]string{"application"}, " OR lower(COALESCE(r.fqdn,'')) LIKE $3 ESCAPE '!' OR lower(COALESCE(r.git_repository,'')) LIKE $3 ESCAPE '!'", "r.name,r.id", func(r row) fields {
			return m("type", "application", "uuid", r.uuid, "name", phpvalue.Nullable(r.name), "status", r.state(), "fqdn", phpvalue.Nullable(r.fqdn), "project_uuid", r.projectUUID,
				"project_name", r.projectName, "match", "name_domain_repo_or_uuid")
		}); err != nil {
			return nil, err
		}
	}
	if slices.Contains(types, "service") {
		if err := matching([]string{"service"}, "", "r.id", func(r row) fields {
			return m("type", "service", "uuid", r.uuid, "name", phpvalue.Nullable(r.name), "status", r.state(), "project_uuid", r.projectUUID, "project_name", r.projectName, "match", "name_or_uuid")
		}); err != nil {
			return nil, err
		}
	}
	if slices.Contains(types, "database") {
		for _, model := range apiwrite.Databases {
			if err := matching([]string{model}, "", "r.id", func(r row) fields {
				return m("type", r.kindName, "resource_kind", "database", "uuid", r.uuid, "name", phpvalue.Nullable(r.name), "status", r.state(), "project_uuid", r.projectUUID,
					"project_name", r.projectName, "match", "name_or_uuid")
			}); err != nil {
				return nil, err
			}
		}
	}
	rank := func(item any) int {
		for _, key := range []string{"uuid", "name"} {
			if strings.ToLower(apiwrite.String(item.(fields).Get(key))) == strings.ToLower(needle) {
				return 0
			}
		}
		return 1
	}
	slices.SortStableFunc(results, func(a, b any) int { return rank(a) - rank(b) })
	results = results[:min(size, len(results))]
	return c.success(c.respond(m("query", needle, "results", results, "count", len(results)), nil, nil))
}

func (c *call) unhealthyServers() ([]any, error) {
	rows, err := c.query(`SELECT s.uuid,s.name,COALESCE(x.is_reachable,false) AS reachable,COALESCE(x.is_usable,false) AS usable FROM servers s JOIN server_settings x ON x.server_id=s.id
 WHERE `+serverFilter+` AND (NOT x.is_reachable OR NOT x.is_usable) ORDER BY s.name,s.id`, c.p.TeamID, c.serverUUIDs())
	for i, item := range rows {
		s := item.(fields)
		status, reason := "unreachable", "server_unreachable"
		if s.Get("reachable") == true {
			status, reason = "unreachable_or_unusable", "server_not_usable"
		}
		rows[i] = m("type", "server", "uuid", s.Get("uuid"), "name", s.Get("name"), "status", status, "is_reachable", s.Get("reachable"), "is_usable", s.Get("usable"), "reason", reason)
	}
	return rows, err
}

// unhealthy gives the resources of a kind that do not run well, by name. PHP counts the removed containers of a service here.
func (c *call) unhealthy(kind string) ([]row, error) {
	rows, err := c.inventory(modelsOf(kind), "", "r.name,r.id")
	return slices.DeleteFunc(rows, func(r row) bool {
		if kind == "service" {
			return looksHealthy(r.listState())
		}
		return !r.unhealthyStatus()
	}), err
}

func listUnhealthy(c *call) (*response, error) {
	sampleOnly := truth(c.args.Get("sample_only"))
	size := 5
	if value := c.args.Get("sample_per_type"); value != nil {
		size = int(max(1, min(20, intOf(value))))
	}
	if c.args.Get("per_page") == nil {
		c.args.Set("per_page", int64(20))
	}
	servers, err := c.unhealthyServers()
	if err != nil {
		return nil, err
	}
	of := map[string][]any{}
	var databases []row
	for _, kind := range []string{"application", "service", "database"} {
		rows, err := c.unhealthy(kind)
		if err != nil {
			return nil, err
		}
		if kind == "database" {
			slices.SortStableFunc(rows, func(a, b row) int { return strings.Compare(a.kindName, b.kindName) })
			databases = rows
		}
		of[kind] = mapRows(rows, func(r row) fields {
			item := m("type", r.kindName)
			status := r.state()
			switch kind {
			case "database":
				item.Set("resource_kind", "database")
			case "service":
				status = r.listState()
			}
			for _, pair := range [][2]any{{"uuid", r.uuid}, {"name", phpvalue.Nullable(r.name)}, {"status", status}, {"project_uuid", r.projectUUID}, {"project_name", r.projectName}, {"reason", "status_not_running"}} {
				item.Set(pair[0].(string), pair[1])
			}
			return item
		})
	}
	counted := len(databases)
	if sampleOnly && counted > size {
		// PHP stops at the engine that fills the sample, so the summary misses the engines after it.
		last := databases[size-1].kindName
		counted = slices.IndexFunc(databases, func(r row) bool { return r.kindName > last })
		if counted < 0 {
			counted = len(databases)
		}
	}
	total := len(servers) + len(of["application"]) + len(of["service"]) + counted
	summary := m("total", total, "servers", len(servers), "applications", len(of["application"]), "services", len(of["service"]), "databases", counted)
	if sampleOnly {
		sample := func(rows []any) []any { return rows[:min(size, len(rows))] }
		return c.success(c.respond(m("sample_only", true, "sample_per_type", size, "summary", summary, "samples", m("servers", sample(servers),
			"applications", sample(of["application"]), "services", sample(of["service"]), "databases", sample(of["database"])),
			"next", suggest("list_unhealthy_resources", m("sample_only", false, "page", 1, "per_page", 20), "Full paginated unhealthy list")), nil, nil))
	}
	p := c.page()
	all := slices.Concat(of["application"], servers, of["service"], of["database"])
	return c.success(c.respond(m("unhealthy", slicePage(p, all), "summary", summary), nil, c.pagination(p, total, m("sample_only", false))))
}

// overview is the data of get_infrastructure_overview.
func (c *call) overview() (fields, error) {
	servers, err := c.query("SELECT s.uuid,s.name,s.ip,x.is_reachable,x.is_usable FROM servers s LEFT JOIN server_settings x ON x.server_id=s.id WHERE "+serverFilter+" ORDER BY s.id",
		c.p.TeamID, c.serverUUIDs())
	if err != nil {
		return nil, err
	}
	unreachable := 0
	for _, item := range servers {
		if item.(fields).Get("is_reachable") == false {
			unreachable++
		}
	}
	projects, err := c.query("SELECT uuid,name FROM projects WHERE team_id=$1 ORDER BY id", c.p.TeamID)
	if err != nil {
		return nil, err
	}
	projects = slices.DeleteFunc(projects, func(item any) bool { return !c.sees(item.(fields).Get("uuid").(string), "", "") })
	rows, err := c.inventory(allModels, "", "r.id")
	if err != nil {
		return nil, err
	}
	total, notRunning, counts := map[string]int{}, map[string]int{}, map[[2]string]int{}
	applications := []string{}
	for _, r := range rows {
		total[r.kind]++
		counts[[2]string{r.projectUUID, r.kind}]++
		if r.kind == "application" {
			applications = append(applications, apiwrite.String(r.id))
		}
		if r.kind == "service" && !looksHealthy(r.listState()) || r.kind != "service" && r.unhealthyStatus() {
			notRunning[r.kind]++
		}
	}
	for _, item := range projects {
		project := item.(fields)
		uuid := project.Get("uuid").(string)
		project.Set("counts", m("applications", counts[[2]string{uuid, "application"}], "services", counts[[2]string{uuid, "service"}], "databases", counts[[2]string{uuid, "database"}]))
	}
	open, err := c.count("SELECT 1 FROM application_deployment_queues WHERE application_id=ANY($1::text[]) AND status IN ('in_progress','queued')", applications)
	if err != nil {
		return nil, err
	}
	return m("coolify_version", c.s.Version, "servers", servers, "projects", projects,
		"counts", m("servers", len(servers), "projects", len(projects), "applications", total["application"], "services", total["service"], "databases", total["database"], "open_deployments", open),
		"health_hints", m("unreachable_servers", unreachable, "applications_not_running", notRunning["application"], "services_not_running", notRunning["service"],
			"databases_not_running", notRunning["database"], "next", suggest("list_unhealthy_resources", m("sample_only", true), "Sample unhealthy resources + full counts"))), nil
}
