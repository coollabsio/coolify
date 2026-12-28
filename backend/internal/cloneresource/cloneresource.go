// Package cloneresource copies and migrates applications, databases and services: the resource and its tags,
// storages, schedules and variables.
//
// PHP has no transaction here. An error that PHP throws in the middle leaves the rows written before it.
package cloneresource

import (
	"errors"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/dns"
	_ "app/internal/envvars" // the model events of a variable
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/storages" // also registers the model events of a storage
	"app/models"
	"golang.org/x/text/width"
)

// Destination is a Docker network with its server.
type Destination struct {
	*apiwrite.Record
	Server *models.Server
}

// FindDestination returns nil for a network that is missing, of another team, or on a server that cannot host resources.
func FindDestination(c *apiwrite.Call, uuid string) (*Destination, error) {
	for _, kind := range []string{"standalone_docker", "swarm_docker"} {
		found, err := c.List(kind, "id", "uuid=$1 AND server_id IN (SELECT id FROM servers WHERE team_id=$2 AND deleted_at IS NULL)", uuid, c.P.TeamID)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			continue
		}
		server, err := models.FirstOrFail[models.Server](c.Ctx, "id", "id=$1", found[0].Raw("server_id"))
		if err != nil {
			return nil, err
		}
		settings, err := models.SettingsOf(c.Ctx, server.ID)
		if err != nil || settings == nil || settings.EffectiveRole() == "build" {
			return nil, err
		}
		return &Destination{found[0], server}, nil
	}
	return nil, nil
}

// AuthorizePlacement checks that the caller can place resources on a server.
func AuthorizePlacement(c *apiwrite.Call, server *models.Server) error {
	rec, err := models.Record(c.Ctx, server)
	if err != nil {
		return err
	}
	return c.Authorize("placeResource", &apiwrite.Resource{Record: rec})
}

// DestinationOf is $resource->destination. It is nil without one, and its server can be nil.
func DestinationOf(u *apiwrite.Unit, resource *apiwrite.Record) (*Destination, error) {
	for _, kind := range []string{"standalone_docker", "swarm_docker"} {
		if apiwrite.ModelOf(kind).Class != resource.Text("destination_type") {
			continue
		}
		found, err := u.List(kind, "id", "id=$1", resource.Raw("destination_id"))
		if err != nil || len(found) == 0 {
			return nil, err
		}
		server, err := models.First[models.Server](u.Ctx, "id", "id=$1", found[0].Raw("server_id"))
		if err != nil {
			return nil, err
		}
		return &Destination{found[0], server}, nil
	}
	return nil, nil
}

var cloneSuffix = regexp.MustCompile(`(?i)(-clone-[a-z0-9]{7,})+$`)

// CloneName is clone_resource_name(): the name without the suffixes of earlier clones, then a new suffix.
func CloneName(name, uuid string) string {
	suffix := "-clone-" + uuid
	return limit(cloneSuffix.ReplaceAllString(name, ""), 255-len(suffix)) + suffix
}

// limit is Str::limit($text, $columns, ”). A wide character takes two columns.
func limit(text string, columns int) string {
	used := 0
	for i, char := range text {
		switch width.LookupRune(char).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			used++
		}
		if used++; used > columns {
			return strings.TrimRight(text[:i], " \n\r\t\v\x00")
		}
	}
	return text
}

// ErrNoServer is returned for a resource with volumes whose server is not known.
var ErrNoServer = errors.New("the resource has no server")

// VolumeError is a reason why a volume cannot be used on the target server.
type VolumeError struct{ Message string }

func (e *VolumeError) Error() string { return e.Message }

// EnsureVolumes is ensureCloneTargetIsAvailable() for each volume: an external volume must exist on another server.
func EnsureVolumes(u *apiwrite.Unit, volumes []*models.LocalPersistentVolume, from, to *models.Server) error {
	if from == nil {
		if len(volumes) == 0 {
			return nil
		}
		return ErrNoServer
	}
	if from.ID == to.ID {
		return nil
	}
	var server *remote.Server
	for _, volume := range volumes {
		if !volume.IsExternal {
			continue
		}
		if server == nil {
			var err error
			if server, err = remote.LoadServer(u.Ctx, u.Tx, to.ID); err != nil {
				return err
			}
			// No row stays locked during the SSH commands.
			if err := u.Commit(); err != nil {
				return err
			}
		}
		name := volume.Name
		out, err := u.Remote.Run(u.Ctx, server, []string{"if docker volume inspect " + remote.Quote(name) + " >/dev/null 2>&1; then echo __COOLIFY_VOLUME_PRESENT__; else echo __COOLIFY_VOLUME_ABSENT__; fi"}, remote.Opts{})
		if err != nil {
			return &VolumeError{err.Error()}
		}
		switch out.Text {
		case "__COOLIFY_VOLUME_PRESENT__":
		case "__COOLIFY_VOLUME_ABSENT__":
			return &VolumeError{"Volume " + name + " does not exist on the target server."}
		default:
			return &VolumeError{"Could not determine whether volume " + name + " exists on the target server."}
		}
	}
	return nil
}

// Copy is one volume, or one host path when Volume is nil.
type Copy struct {
	Source, Target string
	Volume         *int64 // The ID.
}

// Transfer queues the jobs that copy the data. With a destination, the resource moves there afterwards.
func Transfer(u *apiwrite.Unit, resource *apiwrite.Record, from, to *models.Server, copies []Copy, destination *Destination) {
	if len(copies) == 0 {
		return
	}
	volumes := make([]any, len(copies))
	for i, c := range copies {
		volumes[i] = map[string]any{"source": c.Source, "target": c.Target, "volume": phpvalue.Plain(c.Volume)}
	}
	args := handoff.Args{"resource": reference(resource), "sourceServer": handoff.Model("Server", from.ID), "targetServer": handoff.Model("Server", to.ID), "volumes": volumes}
	if destination != nil {
		args["destination"] = reference(destination.Record)
	}
	u.Dispatch(handoff.Job{Class: `App\Queue\GoVolumeTransfer`, Args: args})
}

func reference(rec *apiwrite.Record) handoff.ModelRef {
	return handoff.Model(rec.Model.Class[strings.LastIndexByte(rec.Model.Class, '\\')+1:], rec.ID())
}

// Request is a clone of one resource. The team owns the source and the destination.
type Request struct {
	Team     int64
	TeamWide bool // The caller has write access on the whole team, see dns.Resource.
	Source   *apiwrite.Record
	From     *models.Server // The server of the source. It can be nil.

	Name        string // Empty means a name after the source.
	CopyData    bool
	Destination *Destination
	Unmanaged   bool // The clone of a database keeps the links to secrets. The API does not do that.

	Environment    int64 // The environment of the clone. 0 means the one of the source.
	VolumesChecked bool  // EnsureVolumes accepted the volumes of an application.
}

// copier copies the rows of one resource to its clone.
type copier struct {
	*apiwrite.Unit
	Request
	clone  *apiwrite.Record
	copies []Copy
}

// place puts the clone in its environment.
func (c *copier) place(values *apiwrite.Map) *apiwrite.Map {
	if c.Environment != 0 {
		values.Set("environment_id", c.Environment)
	}
	return values
}

func (c *copier) children(kind, morph string, of *apiwrite.Record, order string) ([]*apiwrite.Record, error) {
	return c.List(kind, order, morph+"_type=$1 AND "+morph+"_id=$2", of.Model.Class, of.ID())
}

func (c *copier) save(rec *apiwrite.Record, values *apiwrite.Map) error {
	if err := rec.Fill(values); err != nil {
		return err
	}
	return c.Save(rec)
}

func (c *copier) tags() error {
	_, err := c.Tx.ExecContext(c.Ctx, `INSERT INTO taggables (tag_id,taggable_id,taggable_type)
 SELECT tag_id,$3,taggable_type FROM taggables WHERE taggable_type=$1 AND taggable_id=$2 ORDER BY tag_id`, c.Source.Model.Class, c.Source.ID(), c.clone.ID())
	return err
}

// volumes replaces the volumes that the clone got from its created event. name gives the name of a volume that
// Coolify owns; an external volume keeps its name.
func (c *copier) volumes(source, clone *apiwrite.Record, name func(string) string) error {
	if _, err := models.DeleteWhere[models.LocalPersistentVolume](c.Ctx, "resource_type=$1 AND resource_id=$2", clone.Model.Class, clone.ID()); err != nil {
		return err
	}
	list, err := c.children("local_persistent_volume", "resource", source, "id")
	if err != nil {
		return err
	}
	for _, volume := range list {
		external, old := apiwrite.Bool(volume.Raw("is_external")), volume.Text("name")
		target := old
		if !external {
			target = name(old)
		}
		// A mounted volume of a SQLite database stays connected to the source only.
		sqlite := volume.Raw("standalone_sqlite_id")
		if source.Model.Type == "application" {
			if sqlite != nil && !external {
				target = clone.UUID() + "-" + old
			}
			sqlite = nil
		}
		copied := c.Replicate(volume, "uuid")
		if err := c.save(copied, apiwrite.M("name", target, "resource_id", clone.ID(), "standalone_sqlite_id", sqlite)); err != nil {
			return err
		}
		if c.CopyData && !external {
			id := copied.ID()
			c.copies = append(c.copies, Copy{old, copied.Text("name"), &id})
		}
	}
	return nil
}

// files is replicateForClone(): a path in the directory of the source moves to the directory of the clone.
func (c *copier) files(source, clone *apiwrite.Record) error {
	list, err := c.children("local_file_volume", "resource", source, "id")
	if err != nil {
		return err
	}
	from, to := storages.Workdir(c.Source), storages.Workdir(c.clone)
	for _, file := range list {
		path := file.Text("fs_path")
		if path == from || strings.HasPrefix(path, from+"/") {
			path = to + strings.TrimPrefix(path, from)
		}
		if err := c.save(c.Replicate(file, "uuid"), apiwrite.M("resource_id", clone.ID(), "fs_path", path)); err != nil {
			return err
		}
	}
	return nil
}

func (c *copier) backups(source, clone *apiwrite.Record) error {
	list, err := c.children("scheduled_database_backup", "database", source, "id")
	if err != nil {
		return err
	}
	for _, backup := range list {
		uuid, err := apiwrite.NewPublicID()
		if err != nil {
			return err
		}
		copied := c.Replicate(backup, "last_execution_at")
		if err := c.save(copied, apiwrite.M("uuid", uuid, "database_id", clone.ID(), "database_type", clone.Model.Class, "team_id", c.Team)); err != nil {
			return err
		}
		if err := c.s3Storages("scheduled_database_backup", backup, copied); err != nil {
			return err
		}
	}
	return nil
}

// s3Storages is copyS3StoragesTo(): only storages of the team of the clone.
func (c *copier) s3Storages(kind string, backup, copied *apiwrite.Record) error {
	_, err := c.Tx.ExecContext(c.Ctx, `INSERT INTO `+kind+`_s3_storage (`+kind+`_id,s3_storage_id,created_at,updated_at)
 SELECT $2,p.s3_storage_id,$3,$3 FROM `+kind+`_s3_storage p JOIN s3_storages s ON s.id=p.s3_storage_id WHERE p.`+kind+`_id=$1 AND s.team_id=$4 ORDER BY p.id`,
		backup.ID(), copied.ID(), c.Now().Format("2006-01-02 15:04:05"), copied.Raw("team_id"))
	return err
}

func (c *copier) tasks(owner string) error {
	list, err := c.List("scheduled_task", "name,id", owner+"=$1", c.Source.ID())
	if err != nil {
		return err
	}
	for _, task := range list {
		if err := c.save(c.Replicate(task, "uuid"), apiwrite.M(owner, c.clone.ID(), "team_id", c.Team)); err != nil {
			return err
		}
	}
	return nil
}

// secretLinks is cloneSecretManagerLinkTo().
func (c *copier) secretLinks() error {
	list, err := models.List[models.SecretManagerLink](c.Ctx, "id", `resourceable_type=$1 AND resourceable_id=$2
 AND integration_token_id IN (SELECT id FROM integration_tokens WHERE team_id=$3)`, c.Source.Model.Class, c.Source.ID(), c.Team)
	if err != nil {
		return err
	}
	for _, link := range list {
		if _, err := models.Create[models.SecretManagerLink](c.Ctx, apiwrite.M("name", link.Name, "integration_token_id", link.IntegrationTokenID,
			"settings", link.Settings.Decode(), "resourceable_id", c.clone.ID(), "resourceable_type", c.clone.Model.Class)); err != nil {
			return err
		}
	}
	return nil
}

// dnsRecords queues records for the hostnames that the source does not have.
func (c *copier) dnsRecords() error {
	manager := dns.New(c.Unit)
	previous, err := manager.Resource(c.Source, c.Team, c.TeamWide).Hostnames()
	if err != nil {
		return err
	}
	_, err = manager.Resource(c.clone, c.Team, c.TeamWide).QueueAutomatic(previous)
	return err
}

func (c *copier) variables(source, clone *apiwrite.Record, except ...string) error {
	list, err := c.children("environment_variable", "resourceable", source, "id")
	if err != nil {
		return err
	}
	for _, variable := range list {
		if err := c.save(c.Replicate(variable, except...), apiwrite.M("resourceable_id", clone.ID(), "resourceable_type", clone.Model.Class)); err != nil {
			return err
		}
	}
	return nil
}

// volumesOf are the volumes of one resource or part.
func volumesOf(u *apiwrite.Unit, owner *apiwrite.Record) ([]*models.LocalPersistentVolume, error) {
	return models.List[models.LocalPersistentVolume](u.Ctx, "id", "resource_type=$1 AND resource_id=$2", owner.Model.Class, owner.ID())
}

// filesOf are the file mounts of one resource or part.
func filesOf(u *apiwrite.Unit, owner *apiwrite.Record) ([]*models.LocalFileVolume, error) {
	return models.List[models.LocalFileVolume](u.Ctx, "id", "resource_type=$1 AND resource_id=$2", owner.Model.Class, owner.ID())
}

// Volumes are the volumes of a resource, with those of the parts of a service.
func Volumes(u *apiwrite.Unit, resource *apiwrite.Record) ([]*models.LocalPersistentVolume, error) {
	owners := []*apiwrite.Record{resource}
	if resource.Model.Type == "service" {
		owners = nil
		for _, kind := range []string{"service_application", "service_database"} {
			parts, err := u.List(kind, "id", "service_id=$1", resource.ID())
			if err != nil {
				return nil, err
			}
			owners = append(owners, parts...)
		}
	}
	var out []*models.LocalPersistentVolume
	for _, owner := range owners {
		volumes, err := volumesOf(u, owner)
		if err != nil {
			return nil, err
		}
		out = append(out, volumes...)
	}
	return out, nil
}
