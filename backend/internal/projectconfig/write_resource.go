package projectconfig

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiview"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/composestore"
	"app/internal/database"
	"app/internal/databases"
	"app/internal/export"
	"app/internal/gitsource"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/services"
	"app/models"
)

// at finds the server and the destination that the file names.
func (w *writer) at(d Desired) (server *models.Server, destination *apiwrite.Record, err error) {
	servers, err := w.serversNamed(d.Entry.Get("server"))
	if err != nil {
		return nil, nil, err
	}
	if len(servers) != 1 {
		return nil, nil, fmt.Errorf(`Server "%s" not found.`, apiwrite.String(d.Entry.Get("server")))
	}
	all, err := w.destinations(servers[0])
	if err != nil {
		return nil, nil, err
	}
	network := d.Entry.Get("destination")
	if network == nil && len(all) == 1 {
		return servers[0], all[0], nil
	}
	i := slices.IndexFunc(all, func(one *apiwrite.Record) bool {
		return network != nil && one.Text("network") == apiwrite.String(network)
	})
	if i < 0 {
		return nil, nil, errors.New("Destination not found.")
	}
	return servers[0], all[i], nil
}

// columns are the stored values of all fields of a table: the value of the file, or the default.
func columns(d Desired, table string, fields []export.Field) *apiwrite.Map {
	values := apiwrite.M()
	for _, f := range fields {
		if f.Table != table {
			continue
		}
		value, found := find(d.Entry, f.Path)
		if !found {
			value = f.Default
		}
		values.Set(f.Column, toStored(f, castTo(f.Type, value)))
	}
	return values
}

// isGeneratedStickySessionCookieName is Application::isGeneratedStickySessionCookieName().
func isGeneratedStickySessionCookieName(name string) bool {
	if name == "lb" {
		return true
	}
	if len(name) != 13 || !strings.HasPrefix(name, "lb_") {
		return false
	}
	for _, letter := range name[3:] {
		if letter < 'a' || letter > 'z' && (letter < '0' || letter > '9') {
			return false
		}
	}
	return true
}

func (d Desired) name() any { return or(d.Entry.Get("name"), d.Key) }

// create writes a new resource of the file.
func (w *writer) create(d Desired) (*apiwrite.Record, error) {
	server, destination, err := w.at(d)
	if err != nil {
		return nil, err
	}
	switch d.kind() {
	case "application":
		app := w.New("application")
		if err := app.Fill(apiwrite.M("environment_id", w.Link.Environment.ID, "config_key", d.Key)); err != nil {
			return nil, err
		}
		return app, w.application(app, d, destination, destination)
	case "service":
		return w.newService(d, server, destination)
	}
	database, err := databases.CreateWithImage(w.Unit, d.kind(), w.Link.Environment.ID, destination, apiwrite.String(d.Entry.Get("image")))
	if err != nil {
		return nil, err
	}
	if err := database.Set("config_key", d.Key); err != nil {
		return nil, err
	}
	return database, w.database(database, d)
}

// update writes a stored resource. old is its destination before the change.
func (w *writer) update(rec *apiwrite.Record, d Desired, old *apiwrite.Record) error {
	server, destination, err := w.at(d)
	if err != nil {
		return err
	}
	switch rec.Model.Type {
	case "application":
		if old == nil {
			old = destination
		}
		return w.application(rec, d, destination, old)
	case "service":
		return w.service(rec, d, server, destination)
	}
	if err := rec.Fill(apiwrite.M("destination_id", destination.ID(), "destination_type", destination.Model.Class)); err != nil {
		return err
	}
	if d.Entry.Get("image") == nil {
		// A new default image must not change the major version of existing data.
		if i := slices.IndexFunc(w.stored, func(s export.Stored) bool { return s.Class() == rec.Model.Class && s.ID() == rec.ID() }); i >= 0 {
			d.Entry = asMap(d.Entry)
			d.Entry.Set("image", w.stored[i].Image())
		}
	}
	return w.database(rec, d)
}

func (w *writer) database(rec *apiwrite.Record, d Desired) error {
	values := columns(d, rec.Model.Table, export.Fields(d.kind()))
	values.Set("name", d.name())
	if err := w.store(rec, values); err != nil {
		return err
	}
	return w.children(rec, d, func(string) bool { return true }, nil)
}

// children writes the records of a resource. more writes the records that need more than the entry, and can be nil.
func (w *writer) children(rec *apiwrite.Record, d Desired, allowed func(key string) bool, more func(key string) error) error {
	managesBackups := d.Entry.Has("storage_backups")
	if managesBackups {
		if err := w.pruneStorageBackups(rec, d.Entry.Get("storage_backups")); err != nil {
			return err
		}
	}
	for _, c := range children(d.kind()) {
		if !allowed(c.key) {
			continue
		}
		var err error
		switch {
		case c.key == "storage_backups":
			if managesBackups {
				err = w.storageBackups(rec, d.Entry.Get(c.key))
			}
		case c.key == "additional_servers":
			err = more(c.key)
		default:
			err = w.child(c.key, rec, d.Entry.Get(c.key))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

var dockerfileHealthCheck = []string{"health_check_interval", "health_check_timeout", "health_check_retries", "health_check_start_period"}

// application writes the columns, settings, records and labels. PHP keeps the destination that the application had before the
// change in the loaded model, so the labels and the additional servers use old.
func (w *writer) application(app *apiwrite.Record, d Desired, destination, old *apiwrite.Record) error {
	fields := export.Fields("application")
	values := columns(d, "applications", fields)
	if get(d.Entry, "scaling", "load_balancer", "sticky_session", "cookie_name") == nil {
		// Keep the name that Coolify chose. In place of a custom name, the model sets a new random name.
		current := app.Text("sticky_session_cookie_name")
		if isGeneratedStickySessionCookieName(current) {
			values.Set("sticky_session_cookie_name", current)
		} else {
			values.Set("sticky_session_cookie_name", nil)
		}
	}
	if apiwrite.Bool(app.Raw("custom_healthcheck_found")) && !truthy(get(d.Entry, "health_check", "enabled")) {
		for _, column := range dockerfileHealthCheck {
			values.Delete(column)
		}
	}
	values.Set("name", d.name())
	values.Set("destination_id", destination.ID())
	values.Set("destination_type", destination.Model.Class)
	values.Set("fqdn", phpvalue.OrNil(strings.Join(domainsOf(d.Entry.Get("domains")), ",")))
	if err := app.Fill(values); err != nil {
		return err
	}
	if err := w.gitSource(app, d.Entry.Get("source")); err != nil {
		return err
	}
	if err := w.SaveWithoutAudit(app); err != nil {
		return err
	}
	settings, err := w.settings(app)
	if err != nil {
		return err
	}
	if err := w.store(settings, columns(d, "application_settings", fields)); err != nil {
		return err
	}
	isCompose := get(d.Entry, "build", "pack") == "dockercompose"
	if err := w.children(app, d, func(key string) bool { return !isCompose || key != "storages" && key != "files" }, func(key string) error {
		return w.additionalServers(app.ID(), apiwrite.Int(old.Raw("server_id")), d.Entry.Get(key))
	}); err != nil {
		return err
	}
	return w.labels(app, settings, old, d)
}

func (w *writer) settings(app *apiwrite.Record) (*apiwrite.Record, error) {
	found, err := w.List("application_setting", "id", "application_id=$1", app.ID())
	if err != nil {
		return nil, err
	}
	if len(found) > 0 {
		return found[0], nil
	}
	return w.Create("application_setting", apiwrite.M("application_id", app.ID()))
}

func (w *writer) gitSource(app *apiwrite.Record, source any) error {
	kind := ""
	for _, candidate := range credentialKinds {
		if kind == "" && get(source, candidate) != nil {
			kind = candidate
		}
	}
	var credential *apiwrite.Record
	if kind != "" {
		var err error
		if credential, _, err = w.credential(kind, apiwrite.String(get(source, kind))); err != nil {
			return err
		}
	}
	switch {
	case kind == "deploy_key":
		values := apiwrite.M("private_key_id", nil, "source_type", nil, "source_id", nil, "repository_project_id", nil)
		if credential != nil {
			values.Set("private_key_id", credential.ID())
		}
		return app.Fill(values)
	case kind == "":
		return app.Fill(apiwrite.M("private_key_id", nil, "source_type", `App\Models\GithubApp`, "source_id", int64(0), "repository_project_id", nil))
	case credential == nil:
		return fmt.Errorf(`Git source "%s" not found.`, apiwrite.String(get(source, kind)))
	}
	changed := app.Raw("source_type") != credential.Model.Class || apiwrite.Int(app.Raw("source_id")) != credential.ID() ||
		apiwrite.String(app.OriginalRaw("git_repository")) != apiwrite.String(app.Raw("git_repository")) || app.Raw("repository_project_id") == nil
	if err := app.Fill(apiwrite.M("private_key_id", nil, "source_type", credential.Model.Class, "source_id", credential.ID())); err != nil || !changed {
		return err
	}
	found, err := w.lookup(kind, credential.ID(), apiwrite.String(app.Raw("git_repository")))
	if err != nil {
		return err
	}
	return app.Fill(apiwrite.M("git_repository", found.Path, "repository_project_id", found.ID))
}

func (w *writer) lookup(kind string, id int64, repository string) (gitsource.Repository, error) {
	client := gitsource.ForJob(w.Service, w.HTTP, w.Remote.Cache)
	if kind == "github_app" {
		app, err := client.Github(w.Ctx, id)
		if err != nil {
			return gitsource.Repository{}, err
		}
		return refusable(client.LookupGithub(w.Ctx, app, repository))
	}
	load, lookup := client.Gitea, client.LookupGitea
	if kind == "gitlab_app" {
		load, lookup = client.Gitlab, client.LookupGitlab
	}
	app, err := load(w.Ctx, id)
	if err != nil {
		return gitsource.Repository{}, err
	}
	return refusable(lookup(w.Ctx, app, repository))
}

// refusable marks the failures of a lookup that PHP throws as a RuntimeException, so that their text can be shown.
func refusable(repository gitsource.Repository, err error) (gitsource.Repository, error) {
	_, clock := errors.AsType[*gitsource.ClockError](err)
	_, connection := errors.AsType[*outbound.ConnectionError](err)
	if err != nil && !clock && !connection && database.Code(err) == "" {
		err = Refused{err.Error()}
	}
	return repository, err
}

func (w *writer) labels(app, settings, destination *apiwrite.Record, d Desired) error {
	labels := apiwrite.String(d.Entry.Get("labels"))
	if apiwrite.Bool(settings.Get("is_container_label_readonly_enabled")) {
		server, err := application.LoadServer(w.Unit, apiwrite.Int(destination.Raw("server_id")))
		if err != nil {
			return err
		}
		if labels, err = application.Join(w.Unit, app, settings, destination, server).Labels(); err != nil {
			return err
		}
	}
	encoded := phpvalue.OrNil(phpvalue.Base64(labels))
	if app.Raw("custom_labels") == encoded {
		return nil
	}
	if err := app.Set("custom_labels", encoded); err != nil {
		return err
	}
	return w.SaveWithoutAudit(app)
}

func (w *writer) newService(d Desired, server *models.Server, destination *apiwrite.Record) (*apiwrite.Record, error) {
	source := services.NewService{
		Environment: w.Link.Environment.ID, Server: server.ID, Destination: destination, Compose: apiwrite.String(d.Entry.Get("compose")),
		Connect: truthy(d.Entry.Get("connect_to_docker_network")), Name: d.name(), Attributes: columns(d, "services", export.Fields("service")),
	}
	source.Attributes.Set("config_key", d.Key)
	if name := d.Entry.Get("template"); name != nil {
		all, err := composestore.Templates(w.Unit)
		if err != nil {
			return nil, err
		}
		if source.Template = all[apiwrite.String(name)]; source.Template == nil {
			return nil, fmt.Errorf(`No one-click template is named "%s".`, apiwrite.String(name))
		}
		source.Compose = source.Template.Compose
	}
	service, err := services.CreateFromCompose(w.Unit, source)
	if err != nil {
		return nil, err
	}
	return service, w.serviceRecords(service, d)
}

func (w *writer) service(service *apiwrite.Record, d Desired, server *models.Server, destination *apiwrite.Record) error {
	values := columns(d, "services", export.Fields("service"))
	for _, one := range []struct {
		column string
		value  any
	}{{"name", d.name()}, {"server_id", server.ID}, {"destination_id", destination.ID()}, {"destination_type", destination.Model.Class}} {
		values.Set(one.column, one.value)
	}
	template := d.Entry.Get("template")
	if source := d.Entry.Get("compose"); source != nil {
		values.Set("service_type", nil)
		values.Set("docker_compose_raw", source)
	} else if template != service.Raw("service_type") {
		source, err := w.template(apiwrite.String(template))
		if err != nil {
			return err
		}
		values.Set("service_type", template)
		values.Set("docker_compose_raw", source)
	}
	if template != nil && export.PredefinedNetwork(apiwrite.String(template)) && d.Entry.Get("connect_to_docker_network") == nil {
		values.Set("connect_to_docker_network", true)
	}
	if err := w.store(service, values); err != nil {
		return err
	}
	if d.Entry.Has("storage_backups") {
		if err := w.pruneStorageBackups(service, d.Entry.Get("storage_backups")); err != nil {
			return err
		}
	}
	if _, err := composestore.ParseService(w.Unit, service); err != nil {
		return err
	}
	return w.serviceRecords(service, d)
}

// serviceRecords writes what Coolify makes from the Compose file. The storage backups need the volumes of the last parse.
func (w *writer) serviceRecords(service *apiwrite.Record, d Desired) error {
	if err := w.parts(service, d.Entry.Get("services")); err != nil {
		return err
	}
	for _, c := range children("service") {
		if c.key != "storage_backups" {
			if err := w.child(c.key, service, d.Entry.Get(c.key)); err != nil {
				return err
			}
		}
	}
	if _, err := composestore.ParseService(w.Unit, service); err != nil {
		return err
	}
	if !d.Entry.Has("storage_backups") {
		return nil
	}
	return w.storageBackups(service, d.Entry.Get("storage_backups"))
}

// parts writes the settings of the Compose services.
func (w *writer) parts(service *apiwrite.Record, desired any) error {
	applications, databases := export.ServiceFields()
	values := func(entry any, fields []export.Field) *apiwrite.Map {
		out := apiwrite.M()
		for _, f := range fields {
			out.Set(f.Column, castTo(f.Type, or(get(entry, f.Path), f.Default)))
		}
		return out
	}
	applicationRows, err := models.List[models.ServiceApplication](w.Ctx, "id", "service_id=$1", service.ID())
	if err != nil {
		return err
	}
	managed := []any{}
	for _, row := range applicationRows {
		entry := get(desired, row.Name)
		attributes := values(entry, applications)
		wanted := domainsOf(get(entry, "domains"))
		if len(wanted) > 0 {
			attributes.Set("fqdn", strings.Join(wanted, ","))
			managed = append(managed, row.Name)
		}
		if !has(entry, "domain_endpoints") {
			// Without a mapping in the file, the stored one stays. A null mapping lets the parser import the URLs of the
			// variables, which would replace the domains of the file.
			endpoints := row.DomainEndpoints.Decode()
			if endpoints == nil && len(wanted) > 0 {
				endpoints = []any{}
			}
			attributes.Set("domain_endpoints", endpoints)
		}
		if err := models.Update(w.Ctx, row, attributes); err != nil {
			return err
		}
	}
	var meta any
	if len(managed) > 0 {
		meta = apiwrite.M("managed_domains", managed)
	}
	if err := service.Set("config_meta", meta); err != nil {
		return err
	}
	if err := w.SaveQuietly(service); err != nil {
		return err
	}
	databaseRows, err := models.List[models.ServiceDatabase](w.Ctx, "id", "service_id=$1", service.ID())
	if err != nil {
		return err
	}
	for _, row := range databaseRows {
		if err := models.Update(w.Ctx, row, values(get(desired, row.Name), databases)); err != nil {
			return err
		}
	}
	return nil
}

// collect stores the values that other resources can reference.
func (w *writer) collect(rec *apiwrite.Record, key string) error {
	set := func(property, value string) {
		if value != "" {
			w.refs["resource."+key+"."+property] = value
		}
	}
	switch rec.Model.Type {
	case "service":
		return nil
	case "application":
		port, _, _ := strings.Cut(rec.Text("ports_exposes"), ",")
		url := "http://" + rec.UUID()
		if port == "0" {
			port = ""
		}
		if port != "" {
			url += ":" + port
		}
		set("internal_url", url)
		set("host", rec.UUID())
		set("port", port)
		return nil
	}
	kind := strings.TrimPrefix(rec.Model.Type, "standalone_")
	url, err := apiview.DatabaseInternalURL(w.Ctx, w.Tx, kind, rec.ID())
	if err != nil {
		return err
	}
	set("internal_url", url)
	set("host", rec.UUID())
	set("port", databasePorts[kind])
	return nil
}

var databasePorts = map[string]string{
	"postgresql": "5432", "mysql": "3306", "mariadb": "3306", "mongodb": "27017", "redis": "6379", "keydb": "6379", "dragonfly": "6379", "clickhouse": "8123",
}
