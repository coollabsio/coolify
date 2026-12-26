package main

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	composephp "app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/resourcestatus"
	"app/internal/vulnerabilities"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("project.resource.index", resourcesPage)
		app.Handle("project.resource.index.rows", resourcesRows)
	})
}

// configStatus is ConfigSyncStatus::forEnvironment(), or nil without a link.
func configStatus(c *webauth.Context, environment int64) (any, error) {
	var suspended, git bool
	var kind, uuid, commit, failure *string
	var plan []byte
	err := c.App.DB.QueryRowContext(c, `SELECT l.suspended_at IS NOT NULL,l.mode='git',r.status,r.uuid,r.commit_sha,r.error,r.plan
 FROM environment_config_links l LEFT JOIN LATERAL (SELECT status,uuid,commit_sha,error,plan FROM environment_config_revisions
 WHERE link_id=l.id AND status NOT IN ('skipped','superseded') ORDER BY id DESC LIMIT 1) r ON TRUE WHERE l.environment_id=$1 LIMIT 1`, environment).
		Scan(&suspended, &git, &kind, &uuid, &commit, &failure, &plan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	status := func(state, tone, label string, message any) inertia.Props {
		return inertia.P("state", state, "tone", tone, "label", label, "needs_attention", state == "waiting" || state == "failed", "message", message)
	}
	none := func(p inertia.Props) (any, error) { return p.With("commit", nil).With("revision_uuid", nil), nil }
	switch {
	case suspended:
		return none(status("paused", "neutral", "Sync paused", nil))
	case kind == nil && git:
		return none(status("waiting_first", "neutral", "Waiting for the first push", nil))
	case kind == nil:
		return none(status("waiting_first", "neutral", "Waiting for the first file", nil))
	}
	var short any
	text := ""
	if commit != nil && *commit != "" && *commit != "0" {
		text = (*commit)[:min(7, len(*commit))]
		short = text
	}
	suffix := func(separator string) string {
		if text == "" {
			return ""
		}
		return separator + text
	}
	var out inertia.Props
	switch *kind {
	case "applied":
		out = status("synced", "success", "Synced"+suffix(" · "), nil)
	case "applying", "planned":
		out = status("applying", "progress", "Applying"+suffix(" "), nil)
	case "waiting_approval":
		var stored struct{ Changes []struct{ Kind, Key string } }
		_ = json.Unmarshal(plan, &stored)
		label := composephp.String(len(stored.Changes)) + " changes need approval"
		if len(stored.Changes) == 1 {
			label = "1 change needs approval"
		}
		var removed, parts []string
		others := 0
		for _, change := range stored.Changes {
			if change.Kind != "remove" {
				others++
			} else if !slices.Contains(removed, change.Key) {
				removed = append(removed, change.Key)
			}
		}
		if len(removed) > 0 {
			parts = append(parts, "removes "+strings.Join(removed, ", "))
		}
		if others == 1 {
			parts = append(parts, "changes 1 setting")
		} else if others > 0 {
			parts = append(parts, "changes "+composephp.String(others)+" settings")
		}
		if parts == nil {
			parts = []string{"has changes"}
		}
		who := "This file"
		if text != "" {
			who = "Commit " + text
		}
		out = status("waiting", "warning", label, who+" "+strings.Join(parts, " and ")+". Deploys from this push wait.")
	default:
		reason := "unknown error."
		if failure != nil && *failure != "" && *failure != "0" {
			reason = *failure
		}
		out = status("failed", "error", "Sync failed", "The last sync failed: "+reason)
	}
	return out.With("commit", short).With("revision_uuid", uuid), nil
}

func resourcesPage(c *webauth.Context) (*webauth.Response, error) {
	p, err := findPlace(c, false)
	if err != nil {
		return nil, err
	}
	if opensCanvas(c, "environment") {
		return c.Redirect(c.Path("project.environment.canvas", p.params()...)), nil
	}
	status, err := configStatus(c, p.environment.id)
	if err != nil {
		return nil, err
	}
	rows, err := resourceRows(c, p, status)
	if err != nil {
		return nil, err
	}
	breadcrumbs, err := placeBreadcrumbs(c, p)
	if err != nil {
		return nil, err
	}
	link := func(allowed bool, name string) any {
		if !allowed {
			return nil
		}
		return c.Path(name, p.params()...)
	}
	e := p.environment
	return c.Render("Project/Resources", inertia.P(
		"title", webshell.Limit(e.name, 10)+" > Resources | Coolify",
		"project", inertia.P("uuid", p.project.uuid, "name", p.project.name, "url", c.Path("project.show", "project_uuid", p.project.uuid)),
		"environment", inertia.P("uuid", e.uuid, "name", e.name,
			"editUrl", link(p.access.Allows("write", p.project.uuid, "", ""), "project.environment.edit"),
			"sharedVariablesUrl", link(true, "shared-variables.environment.show"),
			"createResourceUrl", link(p.allows("write"), "project.resource.create"),
			"listUrl", link(true, "project.resource.index"), "canvasUrl", link(true, "project.environment.canvas"),
			"configStatus", status, "configUrl", link(true, "project.environment.configuration")),
		"resources", rows, "viewMode", shownView(c, "environment", "table"), "listViewUrl", c.Path("shell.list-view", "page", "environment"),
		"resourcesUrl", c.Path("project.resource.index.rows", "environment_uuid", e.uuid), "breadcrumbs", breadcrumbs))
}

// resourcesRows sends the rows again after a status change. The route has no project, so it uses only the current team.
func resourcesRows(c *webauth.Context) (*webauth.Response, error) {
	var project string
	err := c.App.DB.QueryRowContext(c, `SELECT p.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.uuid=$1 AND p.team_id=$2`,
		c.Params["environment_uuid"], c.Team.ID).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, webauth.Missing("Environment")
	}
	if err != nil {
		return nil, err
	}
	c.Params["project_uuid"] = project
	p, err := findPlace(c, false)
	if err != nil {
		var missing *webauth.Abort
		if errors.As(err, &missing) {
			return nil, webauth.Missing("Environment")
		}
		return nil, err
	}
	status, err := configStatus(c, p.environment.id)
	if err != nil {
		return nil, err
	}
	rows, err := resourceRows(c, p, status)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("resources", rows))
}

// listed is one row of a resource list.
type listed struct {
	id                        int64
	table, uuid, name, status string
	description, key, server  *string
	restarts, maximum         int64
	limitReached, functional  bool
	domains                   *string
	logo                      logoSource
	labels                    string
	serviceType               string
	hash, dismissed           *string
}

// working is Server::isFunctional() for the alias s with its settings t.
const working = `COALESCE(t.is_reachable AND t.is_usable AND t.force_disabled=false AND btrim(COALESCE(s.ip,'')) NOT IN ('','1.2.3.4','0.0.0.0','::'),false)`

const destinationServer = ` LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker'`

func listResources(c *webauth.Context, table string, p *place) ([]*listed, error) {
	granted, inEnvironments, resources := p.access.Scope()
	out, err := listWhere(c, table, `r.environment_id=$1 AND ($2 OR $3::text=ANY($4) OR $5::text=ANY($6) OR r.uuid=ANY($7))`,
		p.environment.id, p.access.WholeTeam(), p.project.uuid, granted, p.environment.uuid, inEnvironments, resources)
	slices.SortStableFunc(out, func(a, b *listed) int { return phpvalue.Compare(a.name, b.name) })
	return out, err
}

// listWhere reads the rows of a resource table. where can use r, and d and w for the Docker and Swarm destination.
func listWhere(c *webauth.Context, table, where string, args ...any) ([]*listed, error) {
	joined := ` LEFT JOIN servers s ON s.id=COALESCE(d.server_id,w.server_id) AND s.deleted_at IS NULL LEFT JOIN server_settings t ON t.server_id=s.id`
	columns := `r.id,r.uuid,COALESCE(r.name,''),r.description,r.config_key,s.name,`
	if table == "standalone_influxdbs" {
		columns = strings.Replace(columns, "r.config_key", "NULL::text", 1)
	}
	switch table {
	case "applications":
		columns += working + ` AND NOT EXISTS(SELECT 1 FROM additional_destinations a JOIN servers s ON s.id=a.server_id AND s.deleted_at IS NULL
 LEFT JOIN server_settings t ON t.server_id=s.id WHERE a.application_id=r.id AND NOT ` + working + `),
 COALESCE(r.status,''),COALESCE(r.restart_count,0),COALESCE(r.max_restart_count,0),COALESCE(r.restart_limit_reached AND r.container_present,false),
 r.fqdn,COALESCE(r.is_archive_source,false),COALESCE(r.is_http_basic_auth_enabled,false),COALESCE(r.build_pack,''),COALESCE(r.source_type,''),
 CASE WHEN r.build_pack<>'dockercompose' AND a.is_container_label_readonly_enabled=false THEN COALESCE(r.custom_labels,'') ELSE '' END`
		joined += ` LEFT JOIN application_settings a ON a.application_id=r.id`
	case "services":
		columns += `COALESCE((SELECT ` + working + ` FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id WHERE s.id=r.server_id AND s.deleted_at IS NULL),false),
 '',0,0,false,COALESCE(r.service_type,''),r.template_reference_hash,r.template_dismissed_hash`
	default:
		columns += working + `,COALESCE(r.status,''),COALESCE(r.restart_count,0),0,false`
	}
	out := []*listed{}
	err := webshell.Rows(c, `SELECT `+columns+` FROM `+table+` r`+destinationServer+joined+` WHERE r.deleted_at IS NULL AND `+where+` ORDER BY r.id`, func(rows *sql.Rows) error {
		r := &listed{table: table}
		into := []any{&r.id, &r.uuid, &r.name, &r.description, &r.key, &r.server, &r.functional, &r.status, &r.restarts, &r.maximum, &r.limitReached}
		switch table {
		case "applications":
			into = append(into, &r.domains, &r.logo.archive, &r.logo.basicAuth, &r.logo.buildPack, &r.logo.source, &r.labels)
		case "services":
			into = append(into, &r.serviceType, &r.hash, &r.dismissed)
		}
		if err := rows.Scan(into...); err != nil {
			return err
		}
		out = append(out, r)
		return nil
	}, args...)
	return out, err
}

// readableStatus is the status accessor of a database, and of an application with one server.
func readableStatus(status string) string {
	state, health := status, "unhealthy"
	if before, after, found := strings.Cut(status, "("); found {
		after, _, _ = strings.Cut(after, ")")
		state, health = strings.TrimSpace(before), strings.TrimSpace(after)
	} else if before, after, found := strings.Cut(status, ":"); found {
		state, health = strings.TrimSpace(before), strings.TrimSpace(after)
	}
	return state + ":" + health
}

// combinedStatus is the status of an application on more than one server.
func combinedStatus(main string, others []string) string {
	split := func(status string) (string, string, bool) {
		state, health, found := strings.Cut(status, ":")
		if !found {
			health = status
		}
		return state, health, found
	}
	mainState, mainHealth, _ := split(main)
	state, health := mainState, mainHealth
	for _, other := range others {
		otherState, otherHealth, found := split(other)
		if otherState != mainState {
			state = "degraded"
		}
		if found && otherHealth != mainHealth {
			health = "unhealthy"
		}
	}
	return state + ":" + health
}

// applicationStatuses gives the statuses on the additional servers by application.
func applicationStatuses(c *webauth.Context, ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	return out, webshell.Rows(c, `SELECT a.application_id,COALESCE(a.status,'') FROM additional_destinations a JOIN servers s ON s.id=a.server_id AND s.deleted_at IS NULL
 WHERE a.application_id=ANY($1) ORDER BY a.id`, func(rows *sql.Rows) error {
		var id int64
		var status string
		err := rows.Scan(&id, &status)
		out[id] = append(out[id], status)
		return err
	}, ids)
}

// serviceStatuses is the status of each service from its containers.
func serviceStatuses(c *webauth.Context, ids []int64) (map[int64]string, error) {
	out, parts := map[int64]string{}, map[int64][]string{}
	err := webshell.Rows(c, `SELECT service_id,COALESCE(status,'')||CASE WHEN exclude_from_status THEN ':excluded' ELSE '' END FROM (
 SELECT service_id,status,exclude_from_status,is_removed_from_compose,0 AS o,id FROM service_applications WHERE service_id=ANY($1) AND deleted_at IS NULL
 UNION ALL SELECT service_id,status,exclude_from_status,is_removed_from_compose,1,id FROM service_databases WHERE service_id=ANY($1) AND deleted_at IS NULL) p
 WHERE is_removed_from_compose IS NOT TRUE ORDER BY o,id`, func(rows *sql.Rows) error {
		var id int64
		var status string
		err := rows.Scan(&id, &status)
		parts[id] = append(parts[id], status)
		return err
	}, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		out[id] = resourcestatus.ServiceStatus(parts[id])
	}
	return out, webshell.Rows(c, `SELECT id FROM services r WHERE id=ANY($1) AND (SELECT properties->>'status' IN ('queued','in_progress') AND COALESCE(updated_at,created_at) >
 $2::timestamp - CASE WHEN properties->>'status'='queued' THEN interval '600 seconds' ELSE interval '900 seconds' END
 FROM activity_log WHERE properties->>'type_uuid'=r.uuid ORDER BY created_at DESC LIMIT 1)`, func(rows *sql.Rows) error {
		var id int64
		err := rows.Scan(&id)
		out[id] = "starting:unhealthy"
		return err
	}, ids, c.App.Now().UTC())
}

// taggables gives the tags of records of one model by record.
func taggables(c *webauth.Context, model string, ids []int64) (map[int64][]inertia.Props, error) {
	out := map[int64][]inertia.Props{}
	return out, webshell.Rows(c, `SELECT g.taggable_id,t.id,t.name FROM tags t INNER JOIN taggables g ON t.id=g.tag_id WHERE g.taggable_type=$1 AND g.taggable_id=ANY($2)`, func(rows *sql.Rows) error {
		var record, id int64
		var name string
		err := rows.Scan(&record, &id, &name)
		out[record] = append(out[record], inertia.P("id", id, "name", name))
		return err
	}, model, ids)
}

// resourceModels are the classes of resourceTables.
var resourceModels = map[string]string{"applications": "Application", "services": "Service", "standalone_postgresqls": "StandalonePostgresql",
	"standalone_redis": "StandaloneRedis", "standalone_keydbs": "StandaloneKeydb", "standalone_dragonflies": "StandaloneDragonfly",
	"standalone_clickhouses": "StandaloneClickhouse", "standalone_influxdbs": "StandaloneInfluxdb", "standalone_mongodbs": "StandaloneMongodb",
	"standalone_mysqls": "StandaloneMysql", "standalone_mariadbs": "StandaloneMariadb", "standalone_sqlites": "StandaloneSqlite"}

// listOrder is ListEnvironmentResources::handle().
var listOrder = []string{"applications", "standalone_postgresqls", "standalone_redis", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs",
	"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_sqlites", "services"}

func ids(items []*listed) []int64 {
	out := []int64{}
	for _, item := range items {
		out = append(out, item.id)
	}
	return out
}

// publicDomains is Application::publicUrls().
func (r *listed) publicDomains() any {
	var urls []string
	if phpvalue.Filled(r.labels) {
		urls = dns.LabelURLs(r.labels)
	}
	if urls == nil && r.domains != nil {
		for url := range strings.SplitSeq(*r.domains, ",") {
			if url = phpvalue.Trim(url); composephp.Truthy(url) {
				urls = append(urls, url)
			}
		}
	}
	if joined := strings.Join(urls, ","); composephp.Truthy(joined) {
		return joined
	}
	return nil
}

func resourceRows(c *webauth.Context, p *place, config any) ([]inertia.Props, error) {
	linked := false
	if status, ok := config.(inertia.Props); ok {
		linked = status.Get("state") != "paused"
	}
	markers, err := vulnerabilities.Markers(c.R, c.App.DB, p.team, p.environment.uuid)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, table := range listOrder {
		items, err := listResources(c, table, p)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			continue
		}
		tags, err := taggables(c, `App\Models\`+resourceModels[table], ids(items))
		if err != nil {
			return nil, err
		}
		var catalog []composestore.Entry
		var others map[int64][]string
		var services map[int64]string
		kind, label, route, icon := "database", "Database", "project.database.configuration", "database"
		switch table {
		case "applications":
			kind, label, route, icon = "application", "Application", "project.application.configuration", "browser-code"
			others, err = applicationStatuses(c, ids(items))
		case "services":
			kind, label, route, icon = "service", "Service", "project.service.configuration", "layers"
			if services, err = serviceStatuses(c, ids(items)); err == nil {
				catalog, err = templates(c)
			}
		}
		if err != nil {
			return nil, err
		}
		for _, r := range items {
			update := false
			var domains, logo any
			switch table {
			case "applications":
				if len(others[r.id]) > 0 {
					r.status = combinedStatus(r.status, others[r.id])
				} else {
					r.status = readableStatus(r.status)
				}
				if r.domains != nil {
					r.logo.domains = *r.domains
				}
				domains, logo = r.publicDomains(), applicationLogo(c, r.logo)
			case "services":
				r.status, update = services[r.id], outdatedTemplate(catalog, r)
				logo = serviceLogo(c, catalog, r.serviceType, r.name)
			default:
				r.status = readableStatus(r.status)
				logo = fileLogo(c, databaseLogos[table].name, databaseLogos[table].dark, nil)
			}
			stopped := strings.HasPrefix(r.status, "exited") && r.limitReached
			restarts := r.restarts
			if stopped {
				restarts = max(restarts, r.maximum)
			}
			server := "Unknown"
			if r.server != nil {
				server = *r.server
			}
			var security any
			if marker, ok := markers[r.uuid]; ok {
				security = marker
			}
			own := tags[r.id]
			if own == nil {
				own = []inertia.Props{}
			}
			out = append(out, inertia.P("uuid", r.uuid, "name", r.name, "type", kind, "typeLabel", label, "updateAvailable", update, "fqdn", domains,
				"description", r.description, "status", r.status, "restartLimitReached", stopped, "restartCount", restarts, "maxRestartCount", r.maximum,
				"server_status", r.functional, "hrefLink", c.Path(route, append(p.params(), kind+"_uuid", r.uuid)...),
				"destination", inertia.P("server", inertia.P("name", server)), "tags", own, "security", security,
				"managed", linked && r.key != nil && phpvalue.Filled(*r.key), "logo", logo, "icon", icon))
		}
	}
	return out, nil
}

// templates is get_service_templates().
func templates(c *webauth.Context) (catalog []composestore.Entry, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		catalog, err = composestore.Catalog(u)
		return err
	})
	return catalog, err
}

// outdatedTemplate is TemplateUpdateChecker::showBadge().
func outdatedTemplate(catalog []composestore.Entry, r *listed) bool {
	at := slices.IndexFunc(catalog, func(e composestore.Entry) bool { return r.serviceType != "" && e.Key == r.serviceType })
	if at < 0 {
		return false
	}
	text, _ := catalog[at].Data.Get("compose").(string)
	decoded, err := base64.StdEncoding.DecodeString(text)
	if text == "" || err != nil {
		return false
	}
	current := compose.Fingerprint(string(decoded))
	return (r.hash == nil || *r.hash != current) && (r.dismissed == nil || *r.dismissed != current)
}
