package cloneresource

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/deployqueue"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/storages"
	"app/models"
)

// Migration is the result of MigrateResourceToDestination::handle().
type Migration struct {
	Async      bool
	VolumeJobs int
	Message    string
}

func refuse(message string) error {
	return &apiwrite.ValidationError{Field: "destination_id", Message: message}
}

// Migrate stops a resource and moves it to a network on another server, after a copy of its volumes when copyData is
// set. A *apiwrite.ValidationError is a reason to refuse the move before anything changed.
func Migrate(u *apiwrite.Unit, resource *apiwrite.Record, from, to *Destination, copyData bool) (*Migration, error) {
	if from == nil {
		return nil, refuse("Resource has no destination to migrate from.")
	}
	if from.ID() == to.ID() && from.Model == to.Model {
		return nil, refuse("Resource is already on the selected destination.")
	}
	env := &serverstate.Env{
		DB: u.Effects.Writer, Remote: u.Remote, Queue: u.Queue, Now: u.Now,
		Cache: remote.RedisCache{Values: u.Effects.Redis, Prefix: u.Effects.Prefix},
	}
	target, err := serverstate.Load(u.Ctx, u.Tx, to.Server.ID())
	if err != nil {
		return nil, err
	}
	if !env.Functional(target) {
		return nil, refuse("Target server is not validated and reachable.")
	}
	if proxy := target.ProxyType(); proxy != "NONE" && !target.IsBuild() && target.Proxy.Get("status") != "running" {
		domains, err := hasDomains(u, resource)
		if err != nil {
			return nil, err
		}
		if domains {
			return nil, refuse("The proxy of the target server is not running. Start it on the server page before you migrate a resource with domains.")
		}
	}
	if from.Server == nil || from.Server.ID() == to.Server.ID() {
		return nil, refuse("Migration requires a different server. Choose another server destination.")
	}
	if resource.Model.Type == "application" {
		before, err := deployqueue.BuildPlanOf(u, resource)
		if err != nil {
			return nil, err
		}
		after := before
		after.Servers = []int64{to.Server.ID()} // The move removes the additional servers.
		if err := deployqueue.AuthorizeBuildPlan(u, u.Principal(), resource.Raw("environment_id"), before, after); err != nil {
			return nil, err
		}
	}
	if copyData {
		source, err := serverstate.Load(u.Ctx, u.Tx, from.Server.ID())
		if err != nil {
			return nil, err
		}
		if !env.Functional(source) {
			return nil, refuse("Source server is not functional. Cannot migrate volume data.")
		}
	}
	volumes, err := Volumes(u, resource)
	if err != nil {
		return nil, err
	}
	if err := EnsureVolumes(u, volumes, from.Server, to.Server); err != nil {
		var reason *VolumeError
		if errors.As(err, &reason) {
			return nil, refuse(reason.Message)
		}
		return nil, err
	}
	if err := stop(u, stopping.Deps{Env: env}, resource); err != nil {
		return nil, err
	}
	if copyData {
		if copies := dataOf(volumes); len(copies) > 0 {
			Transfer(u, resource, from.Server, to.Server, copies, to)
			return &Migration{true, len(copies), "Migration started. The resource was stopped and volume data is being transferred. Destination will update when transfer completes. Redeploy afterwards."}, nil
		}
	}
	done := &Migration{Message: "Resource migrated to the new server. Redeploy when ready."}
	if !copyData {
		done.Message = "Resource migrated to the new server. Volume data was not transferred. Redeploy when ready."
	}
	return done, ApplyDestination(u, resource, to)
}

func hasDomains(u *apiwrite.Unit, resource *apiwrite.Record) (bool, error) {
	switch resource.Model.Type {
	case "service":
		parts, err := models.List[models.ServiceApplication](u.Ctx, "id", "service_id=$1", resource.ID())
		return slices.ContainsFunc(parts, func(part *models.ServiceApplication) bool { return !apiwrite.Blank(phpvalue.OrEmpty(part.FQDN)) }), err
	case "application":
		list := []string{resource.Text("fqdn")}
		if resource.Raw("build_pack") == "dockercompose" {
			list = nil
			if services, err := apiwrite.Decode([]byte(resource.Text("docker_compose_domains"))); err == nil {
				list = domainsOf(services)
			}
		}
		return slices.ContainsFunc(list, func(domains string) bool {
			return slices.ContainsFunc(strings.Split(domains, ","), func(domain string) bool { return apiwrite.Bool(apiwrite.Trim(domain)) })
		}), nil
	}
	return false, nil
}

func domainsOf(services any) (list []string) {
	var values []any
	switch services := services.(type) {
	case []any:
		values = services
	case *apiwrite.Map:
		for _, name := range services.Keys() {
			values = append(values, services.Get(name))
		}
	}
	for _, value := range values {
		if service, ok := value.(*apiwrite.Map); ok {
			list = append(list, apiwrite.String(service.Get("domain")))
		}
	}
	return list
}

// dataOf lists each volume and each host path once. Coolify does not own an external volume.
func dataOf(volumes []*apiwrite.Record) (copies []Copy) {
	seen := map[Copy]bool{}
	for _, volume := range volumes {
		if apiwrite.Bool(volume.Raw("is_external")) {
			continue
		}
		place, row := volume.Text("name"), volume
		if !apiwrite.Blank(volume.Raw("host_path")) && apiwrite.Bool(volume.Raw("host_path")) {
			place, row = volume.Text("host_path"), nil
		}
		key := Copy{Source: place}
		if row != nil {
			key.Target = "volume"
		}
		if place == "" || seen[key] {
			continue
		}
		seen[key] = true
		copies = append(copies, Copy{place, place, row})
	}
	return copies
}

// stop stops the containers. PHP ignores a stop that fails.
func stop(u *apiwrite.Unit, d stopping.Deps, resource *apiwrite.Record) error {
	// The stop writes the rows itself, so this transaction must not lock them.
	if err := u.Commit(); err != nil {
		return err
	}
	class := resource.Model.Class[strings.LastIndexByte(resource.Model.Class, '\\')+1:]
	if class == "Application" {
		app, err := stopping.LoadApplication(u.Ctx, d, resource.ID())
		if err != nil || app == nil {
			return err
		}
		if _, err := d.Application(u.Ctx, app, stopping.ApplicationOptions{}); err != nil {
			return err
		}
		return u.Refresh(resource)
	}
	loaded, err := stopping.LoadResource(u.Ctx, d.DB, class, resource.ID(), nil)
	if err != nil || loaded == nil {
		return err
	}
	if class == "Service" {
		_, err = d.Service(u.Ctx, loaded, false, false)
	} else {
		var keep bool
		if class == "StandaloneClickhouse" {
			if keep, err = hasUnnamedData(u, resource, loaded.Server); err != nil {
				return err
			}
		}
		_, err = d.Database(u.Ctx, loaded, stopping.DatabaseOptions{KeepContainer: keep})
	}
	if err != nil {
		return err
	}
	return u.Refresh(resource)
}

// hasUnnamedData is anonymousDataVolume() !== null: only the container knows the volume with the data of an old
// ClickHouse database, so the container must stay.
func hasUnnamedData(u *apiwrite.Unit, database *apiwrite.Record, server *stopping.Server) (bool, error) {
	if server == nil || !server.Functional() {
		return false, nil
	}
	format := `{{range .Mounts}}{{if eq .Destination "/var/lib/clickhouse"}}{{.Type}} {{.Name}}{{end}}{{end}}`
	out, err := u.Remote.Run(u.Ctx, server.Server.Server, []string{"docker inspect --format " + remote.Quote(format) + " " + remote.Quote(database.UUID()) + " 2>/dev/null || true"},
		remote.Opts{IgnoreErrors: true, Short: true})
	if err != nil {
		return false, nil
	}
	kind, name, _ := strings.Cut(apiwrite.Trim(out.Text), " ")
	if kind != "volume" || !apiwrite.PatternOf("VOLUME_NAME_PATTERN").Match(name) {
		return false, nil
	}
	known, err := models.Exists[models.LocalPersistentVolume](u.Ctx, "resource_type=$1 AND resource_id=$2 AND name=$3", database.Model.Class, database.ID(), name)
	return !known, err
}

// ApplyDestination is MigrateResourceToDestination::applyDestination().
func ApplyDestination(u *apiwrite.Unit, resource *apiwrite.Record, to *Destination) error {
	values := apiwrite.M("destination_id", to.ID(), "destination_type", to.Model.Class)
	switch resource.Model.Type {
	case "service":
		values.Set("server_id", to.Raw("server_id"))
	case "application":
		values.Set("status", "exited")
	default:
		values.Set("status", "exited")
		values.Set("started_at", nil)
	}
	if err := resource.Fill(values); err != nil {
		return err
	}
	if err := u.Save(resource); err != nil {
		return err
	}
	owners := []*apiwrite.Record{resource}
	switch resource.Model.Type {
	case "application":
		if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM additional_destinations WHERE application_id=$1", resource.ID()); err != nil {
			return err
		}
		if err := regenerateLabels(u, resource, to); err != nil {
			return err
		}
	case "service":
		owners = nil
		for _, kind := range []string{"service_application", "service_database"} {
			parts, err := u.List(kind, "id", "service_id=$1", resource.ID())
			if err != nil {
				return err
			}
			for _, part := range parts {
				if err := part.Set("status", "exited"); err != nil {
					return err
				}
				if err := u.Save(part); err != nil {
					return err
				}
			}
			owners = append(owners, parts...)
		}
	}
	for _, owner := range owners {
		if err := rewriteFiles(u, owner, resource); err != nil {
			return err
		}
	}
	return nil
}

func regenerateLabels(u *apiwrite.Unit, app *apiwrite.Record, to *Destination) error {
	settings, err := u.List("application_setting", "id", "application_id=$1", app.ID())
	if err != nil || len(settings) == 0 || !apiwrite.Bool(settings[0].Raw("is_container_label_readonly_enabled")) {
		return err
	}
	server, err := application.LoadServer(u, apiwrite.Int(to.Raw("server_id")))
	if err != nil || server.ProxyType == "NONE" {
		return err
	}
	text, err := application.Join(u, app, settings[0], to.Record, server).Labels()
	if err != nil {
		return err
	}
	if err := app.Set("custom_labels", base64.StdEncoding.EncodeToString([]byte(text))); err != nil {
		return err
	}
	return u.Save(app)
}

// rewriteFiles writes the files of one part on the new server. A bind source of a Compose file resolves there only at
// the next start.
func rewriteFiles(u *apiwrite.Unit, owner, resource *apiwrite.Record) error {
	files, err := u.List("local_file_volume", "id", "resource_type=$1 AND resource_id=$2", owner.Model.Class, owner.ID())
	if err != nil {
		return err
	}
	for _, file := range files {
		switch {
		case apiwrite.Bool(file.Raw("is_host_file")):
		case storages.New(u, file, owner, resource).UsesBindSource():
			if err := file.Set("pending_initialization", true); err != nil {
				return err
			}
			if err := u.SaveQuietly(file); err != nil {
				return err
			}
		default:
			storages.Write(u, file)
		}
	}
	return nil
}
