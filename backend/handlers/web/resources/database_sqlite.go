package resources

import (
	"database/sql"
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/databaseops"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/models"
)

// The actions for the application that uses a SQLite database.
var (
	ConnectSQLiteApplication = databaseAction(ofType("sqlite", (*databaseEditor).connectApplication))
	UnlinkSQLiteApplication  = databaseAction((*databaseEditor).unlinkApplication)
)

const sqliteDirectory = "/var/lib/sqlite"

// dataVolume is the Docker volume that holds the files of a SQLite database.
func (p *Page) dataVolume() (string, error) {
	volume, err := models.First[models.LocalPersistentVolume](p.Unit.Ctx, "id", "resource_type=$1 AND resource_id=$2 AND host_path IS NULL", p.Record.Model.Class, p.Record.ID())
	if err != nil {
		return "", err
	}
	if volume == nil {
		return "sqlite-data-" + p.Record.UUID(), nil
	}
	return volume.Name, nil
}

// neighbours are the applications of the team on the server of the database that the user can see.
func (p *Page) neighbours(order string) ([]*webplace.Place, error) {
	server, err := databaseops.ServerID(p.Unit, p.Record)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := p.Unit.List("application", order, `environment_id IN (SELECT e.id FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1)
 AND (destination_type='App\Models\StandaloneDocker' AND destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$2)
 OR destination_type='App\Models\SwarmDocker' AND destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$2))`, p.TeamID, server)
	if err != nil {
		return nil, err
	}
	var out []*webplace.Place
	for _, record := range list {
		place, err := webplace.Of(p.Context, p.Unit, "application", record)
		if err != nil {
			return nil, err
		}
		if place != nil {
			out = append(out, place)
		}
	}
	return out, nil
}

func usesCompose(application *apiwrite.Record) bool {
	return application.Text("build_pack") == "dockercompose"
}

func mountsExternal(application *apiwrite.Record, volume string) bool {
	return slices.Contains(compose.ExternalVolumeNames(application.Text("docker_compose_raw")), volume)
}

// connectedApplication is the application of a connected volume, or nil when it is gone or hidden. exists tells which.
func (p *Page) connectedApplication(volume *models.LocalPersistentVolume) (place *webplace.Place, exists bool, err error) {
	if phpvalue.OrEmpty(volume.ResourceType) != apiwrite.ModelOf("application").Class || volume.ResourceID == nil {
		return nil, false, nil
	}
	record, err := webplace.First(p.Unit, "application", "id", "id=$1", *volume.ResourceID)
	if err != nil || record == nil {
		return nil, false, err
	}
	place, err = webplace.Of(p.Context, p.Unit, "application", record)
	return place, true, err
}

func (p *Page) sqliteProps() (inertia.Props, error) {
	volume, err := p.dataVolume()
	if err != nil {
		return nil, err
	}
	link := func(application *webplace.Place) string {
		return p.RouteURL("project.application.configuration", application.Parameters()...)
	}
	applications, err := p.neighbours("name")
	if err != nil {
		return nil, err
	}
	options := []inertia.Props{}
	for _, application := range applications {
		label := application.Resource.Text("name")
		if application.Project.Name != "" && application.Environment.Name != "" {
			label += " (" + application.Project.Name + " / " + application.Environment.Name + ")"
		}
		if usesCompose(application.Resource) {
			label += " · Docker Compose"
		}
		options = append(options, inertia.P("value", application.Resource.UUID(), "label", label))
	}
	volumes, err := models.List[models.LocalPersistentVolume](p.Unit.Ctx, "id", "standalone_sqlite_id=$1", p.Record.ID())
	if err != nil {
		return nil, err
	}
	connections := []inertia.Props{}
	for _, connected := range volumes {
		name, url := "", any(nil)
		application, _, err := p.connectedApplication(connected)
		if err != nil {
			return nil, err
		}
		if application != nil {
			name, url = application.Resource.Text("name"), link(application)
		}
		connections = append(connections, inertia.P("id", connected.ID, "name", name, "link", url, "mountPath", connected.MountPath))
	}
	if applications, err = p.neighbours("id"); err != nil {
		return nil, err
	}
	composed := []inertia.Props{}
	for _, application := range applications {
		if usesCompose(application.Resource) && mountsExternal(application.Resource, volume) {
			composed = append(composed, inertia.P("id", application.Resource.ID(), "name", application.Resource.Text("name"), "link", link(application)))
		}
	}
	return inertia.P("files", strings.ReplaceAll(p.Record.Text("sqlite_databases"), ",", ", "), "mountPath", sqliteDirectory, "applicationOptions", options,
		"connections", connections, "composeConnections", composed), nil
}

// connectApplication is SqliteApplicationConnections::connect(). An application with a Compose file gets the lines to add.
func (e *databaseEditor) connectApplication() (*webauth.Response, error) {
	volume, err := e.dataVolume()
	if err != nil {
		return nil, err
	}
	form := e.in.Only("applicationUuid", "mountPath")
	form.Set("volumeName", volume)
	messages := apiwrite.Messages{"applicationUuid.required": "Select an application first."}
	for from, to := range map[string]string{"volumeMountPathMessages()": "mountPath", "volumeNameMessages()": "volumeName"} {
		for key, text := range apiwrite.MessagesOf(from) {
			_, rule, _ := strings.Cut(key, ".")
			messages[to+"."+rule] = text
		}
	}
	if err := invalid(form.Validate(messages, apiwrite.F("applicationUuid", "required|string"),
		apiwrite.F("mountPath", append([]any{"required"}, apiwrite.RulesOf("volumeMountPathRules()")...)...), apiwrite.F("volumeName", apiwrite.RulesOf("volumeNameRules()")...))); err != nil {
		return nil, err
	}
	mount := form.Text("mountPath")
	applications, err := e.neighbours("name")
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(applications, func(place *webplace.Place) bool { return place.Resource.UUID() == form.Text("applicationUuid") })
	if at < 0 {
		return Error(e.Context, "The selected application is not available on this server.")
	}
	place := applications[at]
	application, name := place.Resource, place.Resource.Text("name")
	if err := place.Authorize("update"); err != nil {
		return nil, err
	}
	if usesCompose(application) {
		if mountsExternal(application, volume) {
			return Error(e.Context, E(name+" already mounts this database volume in its compose file."))
		}
		return Toasts(e.Context, inertia.P("composeSnippet", volumeSnippet(application, volume, mount), "composeApplicationName", application.Get("name")))
	}
	extra, err := e.Unit.Exists("additional_destinations a JOIN servers s ON s.id=a.server_id WHERE a.application_id=$1 AND s.deleted_at IS NULL", application.ID())
	if err != nil {
		return nil, err
	}
	if extra {
		return Error(e.Context, "Applications that use multiple servers cannot have persistent storage because volumes are not shared between servers.")
	}
	linked, err := models.Exists[models.LocalPersistentVolume](e.Unit.Ctx, "resource_type=$1 AND resource_id=$2 AND standalone_sqlite_id=$3", application.Model.Class, application.ID(), e.Record.ID())
	if err != nil {
		return nil, err
	}
	if linked {
		return Error(e.Context, E(name+" already mounts this database volume."))
	}
	var created *models.LocalPersistentVolume
	err = e.Unit.Savepoint(func() (err error) {
		created, err = models.Create[models.LocalPersistentVolume](e.Unit.Ctx, apiwrite.M("name", volume, "mount_path", mount, "host_path", nil, "standalone_sqlite_id", e.Record.ID(),
			"resource_id", application.ID(), "resource_type", application.Model.Class, "is_preview_suffix_enabled", false))
		return err
	})
	if apiwrite.IsUniqueViolation(err) {
		// PHP shows the SQL text of the unique index here.
		return Error(e.Context, E(name+" already has a volume with this name."))
	}
	if err != nil {
		return nil, err
	}
	if err := e.auditVolume("created", place, created); err != nil {
		return nil, err
	}
	return Toasts(e.Context, inertia.P("redirect", e.Path("project.application.persistent-storage", place.Parameters()...)))
}

// volumeSnippet declares the volume as external, because Coolify uses the name of an external volume as written.
func volumeSnippet(application *apiwrite.Record, volume, mount string) string {
	service := any("app")
	if document, err := compose.ParseDocument(application.Text("docker_compose_raw")); err == nil {
		if document, ok := document.(*php.Array); ok {
			if services, ok := document.Get("services").(*php.Array); ok && len(services.Keys()) > 0 {
				service = services.Keys()[0]
			}
		}
	}
	return yaml.Dump(php.Map("services", php.Map(service, php.Map("volumes", php.List(volume+":"+mount))), "volumes", php.Map(volume, php.Map("external", true))),
		yaml.Options{Inline: 4, Indent: 2})
}

// auditVolume is auditStorageChange() for a volume of an application that a SQLite database shares.
func (e *databaseEditor) auditVolume(action string, application *webplace.Place, volume *models.LocalPersistentVolume) error {
	var hostPath any
	if volume.HostPath != nil {
		hostPath = *volume.HostPath
	}
	return e.Unit.Audit("ui.application.storage_"+action, apiwrite.M("team_id", application.Team, "application_uuid", application.Resource.UUID(),
		"application_name", application.Resource.Get("name"), "storage_uuid", volume.UUID, "storage_id", volume.ID, "storage_type", "persistent",
		"storage_name", volume.Name, "mount_path", volume.MountPath, "host_path", hostPath,
		"standalone_sqlite_uuid", e.Record.UUID(), "standalone_sqlite_name", e.Record.Get("name")))
}

// unlinkApplication removes the mount from the application. The Docker volume and its data stay.
func (e *databaseEditor) unlinkApplication() (*webauth.Response, error) {
	if e.kind != "sqlite" {
		return nil, webauth.NotFound
	}
	if err := e.Authorize("view"); err != nil {
		return nil, err
	}
	if err := invalid(e.in.Validate(nil, apiwrite.F("id", "required|integer"))); err != nil {
		return nil, err
	}
	id := apiwrite.Int(e.in.Get("id"))
	volume, err := models.First[models.LocalPersistentVolume](e.Unit.Ctx, "", "standalone_sqlite_id=$1 AND id=$2", e.Record.ID(), id)
	if err != nil {
		return nil, err
	}
	if volume == nil {
		missing := webauth.Missing("LocalPersistentVolume")
		missing.Message = strings.TrimSuffix(missing.Message, ".") + " " + apiwrite.String(id)
		return nil, missing
	}
	application, exists, err := e.connectedApplication(volume)
	switch {
	case err != nil:
		return nil, err
	case application != nil:
		err = application.Authorize("update")
	case exists: // The access of the user hides it.
		err = webauth.Translated(apiwrite.Denied("You need at least admin or owner permissions to update this application."))
	default:
		err = e.Authorize("update")
	}
	if err != nil {
		return nil, err
	}
	if err := models.Delete(e.Unit.Ctx, volume); err != nil {
		return nil, err
	}
	if application != nil {
		if err := e.auditVolume("deleted", application, volume); err != nil {
			return nil, err
		}
	}
	return Success(e.Context, "Application unlinked. Redeploy it to apply the change.")
}
