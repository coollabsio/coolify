// Package search has the global search of the shell and the dialogs that it opens.
package search

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/s3storages"
	"app/handlers/web/sources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	composephp "app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/logos"
	"app/internal/newresource"
	"app/internal/notify"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/privatekeys"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

const searchLifetime = 5 * time.Minute

// Index is SearchController::index().
func Index(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	nodesEnabled, err := clusternode.Enabled(c)
	if err != nil {
		return nil, err
	}
	var resources *phpserialize.Value
	if access.WholeTeam() {
		resources, err = searchedResources(c, access, nodesEnabled)
	} else {
		resources, err = searchable(c, access, nodesEnabled)
	}
	if err != nil {
		return nil, err
	}
	resources, err = visibleTo(c, access, resources, nodesEnabled)
	if err != nil {
		return nil, err
	}
	writer := access.Allows("write", "", "", "")
	items := []any{}
	add := func(item navigationItem) {
		if item.seen(c, writer) {
			items = append(items, inertia.P("name", item.name, "type", "navigation", "description", item.description, "link", c.RouteURL(item.route), "search_text", item.search))
		}
	}
	for _, item := range searchNavigation {
		if access.WholeTeam() || slices.Contains(limitedPages, item.route) {
			add(item)
		}
	}
	for _, item := range resources.Items() {
		items = append(items, item.Value)
	}
	offered, err := creatableItems(c, writer)
	if err != nil {
		return nil, err
	}
	clusterPages := inertia.P()
	if nodesEnabled {
		clusterPages = clusterPageRegistry(c)
	}
	return c.JSON(http.StatusOK, inertia.P("searchable", items, "creatable", offered, "clusterPages", clusterPages, "developerCommands", c.App.Env == "local",
		"urls", inertia.P("vulnerabilities", c.RouteURL("vulnerabilities"), "serverCreate", c.Path("server.create"), "canvas", c.Path("deploy-canvas"),
			"clusterServerCreate", c.Path("node.onboarding"))))
}

// creatableItems is BuildCreatableItems.
func creatableItems(c *webauth.Context, writer bool) ([]inertia.Props, error) {
	items := []inertia.Props{}
	for _, item := range creatable {
		if !item.seen(c, writer) {
			continue
		}
		props := inertia.P("name", item.text[0], "description", item.text[1], "quickcommand", item.text[2], "type", item.text[3], "category", item.text[4])
		for i := 5; i < len(item.text); i += 2 {
			props = props.With(item.text[i], item.text[i+1])
		}
		items = append(items, props)
	}
	if !writer {
		return items, nil
	}
	var catalog []composestore.Entry
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		catalog, err = composestore.Catalog(u)
		return err
	})
	for _, entry := range catalog {
		name := apiwrite.Headline(entry.Key)
		description := any("Deploy " + name)
		if entry.Data.Has("slogan") {
			description = entry.Data.Get("slogan")
		}
		service := append(inertia.P("name", name, "description", description, "type", newresource.OneClick+entry.Key, "category", "Services", "resourceType", "service"),
			logos.TemplateProps(c, entry.Data.Get("logo"))...)
		for _, flag := range []string{"amd_only", "arm_only", "outdated"} {
			if apiwrite.Bool(entry.Data.Get(flag)) {
				service = service.With(flag, true)
			}
		}
		items = append(items, service)
	}
	return items, err
}

// searchedResources are the resources of the team from the cache that PHP and Go share. A member with grants on some projects
// never reads or writes it.
func searchedResources(c *webauth.Context, access *webauth.Access, nodesEnabled bool) (*phpserialize.Value, error) {
	name := "global_search_items_" + strconv.FormatInt(c.Team.ID, 10)
	cached, err := c.App.Cached(c, name)
	if err != nil {
		return nil, err
	}
	if cached != "" {
		if stored, err := phpserialize.FromCache(cached); err == nil && stored.Kind() == phpserialize.Array {
			return stored, nil
		}
	}
	items, err := searchable(c, access, nodesEnabled)
	if err != nil {
		return nil, err
	}
	return items, c.App.Redis.Set(c, c.App.CachePrefix+name, items.ForCache(), searchLifetime).Err()
}

// found is one entry of the search. fields are names and values.
func found(id int64, name, kind string, fields ...any) *phpserialize.Value {
	item := phpserialize.List()
	item.Set("id", phpserialize.Number(id))
	item.Set("name", phpserialize.Text(name))
	item.Set("type", phpserialize.Text(kind))
	for i := 0; i < len(fields); i += 2 {
		value := fields[i+1]
		if text, ok := value.(*string); ok {
			if value = nil; text != nil {
				value = *text
			}
		}
		item.Set(fields[i].(string), phpserialize.From(value))
	}
	return item
}

// searchable is BuildSearchIndex::searchableResources() for the records that the user can see.
func searchable(c *webauth.Context, access *webauth.Access, nodesEnabled bool) (*phpserialize.Value, error) {
	items := phpserialize.List()
	parts := []func(*webauth.Context, *webauth.Access, *phpserialize.Value) error{searchApplications, searchServices, searchDatabases, searchServers, searchPlaces}
	if nodesEnabled {
		parts = append(parts, searchClusters)
	}
	for _, part := range parts {
		if err := part(c, access, items); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// inTeam joins the environment and the project, and keeps the resources of the team ($1) that the user can see.
const inTeam = ` JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND r.deleted_at IS NULL AND ($2 OR p.uuid=ANY($3) OR e.uuid=ANY($4) OR r.uuid=ANY($5)) ORDER BY r.name,r.id`

func visibleArgs(c *webauth.Context, access *webauth.Access) []any {
	projects, environments, resources := access.Scope()
	return []any{c.Team.ID, access.WholeTeam(), projects, environments, resources}
}

// located is a resource with the names of its place.
type located struct {
	id                                                             int64
	uuid, name, project, projectName, environment, environmentName string
	description                                                    *string
}

const locatedColumns = `r.id,r.uuid,COALESCE(r.name,''),r.description,p.uuid,p.name,e.uuid,e.name`

func (l *located) into() []any {
	return []any{&l.id, &l.uuid, &l.name, &l.description, &l.project, &l.projectName, &l.environment, &l.environmentName}
}

func (l *located) link(c *webauth.Context, kind string) string {
	return c.RouteURL("project."+kind+".configuration", "project_uuid", l.project, "environment_uuid", l.environment, kind+"_uuid", l.uuid)
}

func searchApplications(c *webauth.Context, access *webauth.Access, items *phpserialize.Value) error {
	return webshell.Rows(c, `SELECT `+locatedColumns+`,COALESCE(r.fqdn,''),COALESCE(r.build_pack,''),COALESCE(r.docker_compose_domains,''),
 CASE WHEN r.build_pack<>'dockercompose' AND s.is_container_label_readonly_enabled=false THEN COALESCE(r.custom_labels,'') ELSE '' END
 FROM applications r LEFT JOIN application_settings s ON s.application_id=r.id`+inTeam, func(rows *sql.Rows) error {
		var app located
		var fqdn, buildPack, compose, labels string
		if err := rows.Scan(append(app.into(), &fqdn, &buildPack, &compose, &labels)...); err != nil {
			return err
		}
		var domains []string
		if phpvalue.Filled(labels) {
			domains = dns.LabelURLs(labels)
		}
		if domains == nil {
			domains = splitDomains(fqdn)
		}
		if buildPack == "dockercompose" && composephp.Truthy(compose) {
			domains = append(domains, composeSearchDomains(compose)...)
		}
		items.Append(found(app.id, app.name, "application", "uuid", app.uuid, "description", app.description, "link", app.link(c, "application"),
			"project", app.projectName, "environment", app.environmentName, "fqdns", strings.Join(domains[:min(2, len(domains))], ", "),
			"search_text", phpvalue.ASCIILower(app.name+" "+phpvalue.OrEmpty(app.description)+" "+strings.Join(domains, " ")+" "+app.uuid+"  application applications app apps")))
		return nil
	}, visibleArgs(c, access)...)
}

func splitDomains(text string) []string {
	var out []string
	for domain := range strings.SplitSeq(text, ",") {
		if domain = phpvalue.Trim(domain); composephp.Truthy(domain) {
			out = append(out, domain)
		}
	}
	return out
}

// composeSearchDomains merges the entries of all Compose services as array_merge() does: a later service overwrites an equal name.
func composeSearchDomains(stored string) []string {
	decoded, _ := phpvalue.Decode([]byte(stored))
	services, _ := decoded.(*phpvalue.Map)
	if services == nil {
		return nil
	}
	merged, plain := phpserialize.List(), 0
	for _, service := range services.Keys() {
		switch entries := services.Get(service).(type) {
		case *phpvalue.Map:
			for _, name := range entries.Keys() {
				merged.Set("name:"+name, phpserialize.Text(composephp.String(entries.Get(name))))
			}
		case []any:
			for _, entry := range entries {
				merged.Set("item:"+strconv.Itoa(plain), phpserialize.Text(composephp.String(entry)))
				plain++
			}
		}
	}
	var out []string
	for _, item := range merged.Items() {
		text, _ := item.Value.Str()
		out = append(out, text)
	}
	return out
}

func searchServices(c *webauth.Context, access *webauth.Access, items *phpserialize.Value) error {
	return webshell.Rows(c, `SELECT `+locatedColumns+`,
 ARRAY(SELECT COALESCE(a.fqdn,'') FROM service_applications a WHERE a.service_id=r.id AND a.deleted_at IS NULL ORDER BY a.id),
 ARRAY(SELECT a.name FROM service_applications a WHERE a.service_id=r.id AND a.deleted_at IS NULL ORDER BY a.id),
 ARRAY(SELECT d.name FROM service_databases d WHERE d.service_id=r.id AND d.deleted_at IS NULL ORDER BY d.id)
 FROM services r`+inTeam, func(rows *sql.Rows) error {
		var service located
		var fqdns, applications, databases []string
		if err := rows.Scan(append(service.into(), &fqdns, &applications, &databases)...); err != nil {
			return err
		}
		domains := []string{}
		for _, fqdn := range fqdns {
			if composephp.Truthy(fqdn) {
				for domain := range strings.SplitSeq(fqdn, ",") {
					domains = append(domains, phpvalue.Trim(domain))
				}
			}
		}
		items.Append(found(service.id, service.name, "service", "uuid", service.uuid, "description", service.description, "link", service.link(c, "service"),
			"project", service.projectName, "environment", service.environmentName, "fqdns", strings.Join(domains[:min(2, len(domains))], ", "),
			"search_text", phpvalue.ASCIILower(service.name+" "+phpvalue.OrEmpty(service.description)+" "+strings.Join(domains, " ")+" "+service.uuid+" "+strings.Join(applications, " ")+" "+
				strings.Join(databases, " ")+" service services")))
		return nil
	}, visibleArgs(c, access)...)
}

// searchedDatabases are the tables in the order of the search, with their names.
var searchedDatabases = [][2]string{{"standalone_postgresqls", "postgresql"}, {"standalone_mysqls", "mysql"}, {"standalone_mariadbs", "mariadb"}, {"standalone_mongodbs", "mongodb"},
	{"standalone_redis", "redis"}, {"standalone_keydbs", "keydb"}, {"standalone_dragonflies", "dragonfly"}, {"standalone_clickhouses", "clickhouse"},
	{"standalone_influxdbs", "influxdb"}, {"standalone_sqlites", "sqlite"}}

func searchDatabases(c *webauth.Context, access *webauth.Access, items *phpserialize.Value) error {
	for _, engine := range searchedDatabases {
		words := engine[1]
		if words == "redis" {
			words = "redis valkey"
		}
		err := webshell.Rows(c, `SELECT `+locatedColumns+` FROM `+engine[0]+` r`+inTeam, func(rows *sql.Rows) error {
			var database located
			if err := rows.Scan(database.into()...); err != nil {
				return err
			}
			items.Append(found(database.id, database.name, "database", "subtype", engine[1], "uuid", database.uuid, "description", database.description,
				"link", database.link(c, "database"), "project", database.projectName, "environment", database.environmentName,
				"search_text", phpvalue.ASCIILower(database.name+" "+database.uuid+" "+words+" "+phpvalue.OrEmpty(database.description)+" database databases db")))
			return nil
		}, visibleArgs(c, access)...)
		if err != nil {
			return err
		}
	}
	return nil
}

func searchServers(c *webauth.Context, access *webauth.Access, items *phpserialize.Value) error {
	if !access.WholeTeam() {
		return nil
	}
	return c.Write(func(u *apiwrite.Unit) error {
		settings, err := models.Load[models.InstanceSettings](u.Ctx, "id=0")
		if err != nil {
			return err
		}
		servers, err := models.ListOwned[models.Server](u.Ctx, c.Team.ID, "name,id", "true")
		for _, server := range servers {
			items.Append(found(server.ID, server.Name, "server", "uuid", server.UUID, "description", server.Description,
				"link", notify.BaseURL(settings)+"/server/"+server.UUID, "project", nil, "environment", nil,
				"search_text", phpvalue.ASCIILower(server.Name+" "+server.IP+" "+phpvalue.OrEmpty(server.Description)+" server servers")))
		}
		return err
	})
}

func resourceCount(count int64) string {
	switch count {
	case 0:
		return "No resources"
	case 1:
		return "1 resource"
	}
	return fmt.Sprintf("%d resources", count)
}

// searchPlaces adds the projects and the environments. The numbers count applications and services only.
func searchPlaces(c *webauth.Context, access *webauth.Access, items *phpserialize.Value) error {
	projects, err := places.TeamProjects(c, access, "LOWER(name),id")
	if err != nil {
		return err
	}
	ids, byID := []int64{}, map[int64]*places.Project{}
	for _, p := range projects {
		ids, byID[p.ID] = append(ids, p.ID), p
	}
	counts := map[int64]int64{}
	err = webshell.Rows(c, `SELECT r.environment_id,count(*) FROM (SELECT environment_id,uuid FROM applications WHERE deleted_at IS NULL
 UNION ALL SELECT environment_id,uuid FROM services WHERE deleted_at IS NULL) r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND ($2 OR p.uuid=ANY($3) OR e.uuid=ANY($4) OR r.uuid=ANY($5)) GROUP BY r.environment_id`, func(rows *sql.Rows) error {
		var id, count int64
		err := rows.Scan(&id, &count)
		counts[id] = count
		return err
	}, visibleArgs(c, access)...)
	if err != nil {
		return err
	}
	environments := []*phpserialize.Value{}
	err = webshell.Rows(c, `SELECT id,project_id,uuid,name,description FROM environments WHERE project_id=ANY($1) ORDER BY name,id`, func(rows *sql.Rows) error {
		var e places.Environment
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.UUID, &e.Name, &e.Description); err != nil {
			return err
		}
		p := byID[e.ProjectID]
		if !access.OpensEnvironment(p.UUID, e.UUID) {
			return nil
		}
		p.Environments, p.Resources = append(p.Environments, e), p.Resources+counts[e.ID]
		description := "Project: " + p.Name
		if e.Description != nil && composephp.Truthy(*e.Description) {
			description += " • " + *e.Description
		}
		environments = append(environments, found(e.ID, e.Name, "environment", "uuid", e.UUID, "description", description,
			"link", c.RouteURL("project.resource.index", "project_uuid", p.UUID, "environment_uuid", e.UUID), "project", p.Name, "environment", nil,
			"resource_count", resourceCount(counts[e.ID]), "search_text", phpvalue.ASCIILower(e.Name+" "+phpvalue.OrEmpty(e.Description)+" "+p.Name+" environment")))
		return nil
	}, ids)
	if err != nil {
		return err
	}
	for _, p := range projects {
		link := c.RouteURL("project.show", "project_uuid", p.UUID)
		if len(p.Environments) == 1 {
			link = c.RouteURL("project.resource.index", "project_uuid", p.UUID, "environment_uuid", p.Environments[0].UUID)
		}
		items.Append(found(p.ID, p.Name, "project", "uuid", p.UUID, "description", p.Description, "link", link, "project", nil, "environment", nil,
			"resource_count", resourceCount(p.Resources), "environment_count", len(p.Environments),
			"search_text", phpvalue.ASCIILower(p.Name+" "+phpvalue.OrEmpty(p.Description)+" project projects")))
	}
	for _, environment := range environments {
		items.Append(environment)
	}
	return nil
}

// CreateForm is SearchController::createForm().
func CreateForm(c *webauth.Context) (*webauth.Response, error) {
	if !c.Team.Admin() {
		return nil, webauth.Forbidden
	}
	var form inertia.Props
	var err error
	switch c.Params["type"] {
	case "storage":
		form, err = s3storages.CreateForm(c)
	case "private-key":
		form = inertia.P("create", privatekeys.FormProps(c))
	default:
		form, err = sources.GithubForm(c)
	}
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, form)
}

func StoreProject(c *webauth.Context) (*webauth.Response, error) {
	path, err := places.CreateProject(c)
	return searchCreated(c, c.URL(path), err)
}

func StoreTeam(c *webauth.Context) (*webauth.Response, error) {
	return searchCreated(c, c.Path("team.index"), c.CreateTeam())
}

// searchCreated answers the small forms of the search. They show the message of a refused value.
func searchCreated(c *webauth.Context, location string, err error) (*webauth.Response, error) {
	var invalid *webauth.Invalid
	if errors.As(err, &invalid) {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", invalid.Summary()))
	}
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", location))
}
