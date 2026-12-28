// Package storages ports App\Models\LocalFileVolume: its model events, its place on the server, and the bind source
// of the Compose file that it belongs to. Import it wherever a file storage is created, copied or deleted.
// It also has the checks of storage paths and of shared volumes, and the backup schedules of storages.
package storages

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/dockerconf"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/models"
)

const (
	kind       = "local_file_volume"
	morph      = `App\Models\LocalFileVolume`
	configured = "/data/coolify/"
)

// File is a LocalFileVolume with the resource that owns it.
type File struct {
	*models.LocalFileVolume
	// Resource is the application, the standalone database, or the part of the service.
	Resource *apiwrite.Record
	// Owner is the service of a part, and else the resource.
	Owner *apiwrite.Record

	unit    *apiwrite.Unit
	unsaved *apiwrite.Record // See Change.
}

// Of loads the owner of a file storage. The storage can be new.
func Of(u *apiwrite.Unit, volume *models.LocalFileVolume) (*File, error) {
	class := phpvalue.OrEmpty(volume.ResourceType)
	for _, name := range append([]string{"application", "service_application", "service_database"}, apiwrite.Databases...) {
		if apiwrite.ModelOf(name).Class != class {
			continue
		}
		resource, err := one(u, name, volume.ResourceID)
		if err != nil || resource == nil {
			return nil, err
		}
		owner := resource
		if strings.HasPrefix(name, "service_") {
			if owner, err = one(u, "service", resource.Raw("service_id")); err != nil || owner == nil {
				return nil, err
			}
		}
		return New(u, volume, resource, owner), nil
	}
	return nil, nil
}

// New is Of for a caller that has the owner already.
func New(u *apiwrite.Unit, volume *models.LocalFileVolume, resource, owner *apiwrite.Record) *File {
	return &File{LocalFileVolume: volume, Resource: resource, Owner: owner, unit: u}
}

func one(u *apiwrite.Unit, name string, id any) (*apiwrite.Record, error) {
	rows, err := u.List(name, "id", "id=$1", id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// Workdir is $resource->workdir() of an application, service or standalone database.
func Workdir(owner *apiwrite.Record) string {
	switch owner.Model.Type {
	case "application":
		return configured + "applications/" + owner.UUID()
	case "service":
		return configured + "services/" + owner.UUID()
	}
	return configured + "databases/" + owner.UUID()
}

func (f *File) partName() string {
	if f.Resource == f.Owner {
		return ""
	}
	return f.Resource.Text("name")
}

func (f *File) hasCompose() bool {
	return (f.Owner.Model.Type == "application" || f.Owner.Model.Type == "service") && f.Owner.Text("docker_compose_raw") != ""
}

// UsesBindSource is usesComposeBindSource().
func (f *File) UsesBindSource() bool {
	return f.hasCompose() && compose.MountsBind(f.Owner.Text("docker_compose_raw"), f.partName(), phpvalue.OrEmpty(f.MountPath))
}

// Directories is contentBaseDirectories(): the working directory, and the directory of "./" sources when it differs.
func (f *File) Directories() []string { return Directories(f.Owner) }

// Directories are the ones of each file of the resource.
func Directories(owner *apiwrite.Record) []string {
	directories := []string{Workdir(owner)}
	if owner.Model.Type == "service" && apiwrite.Int(owner.Raw("compose_parsing_version")) == 3 {
		directories = append(directories, configured+"applications/"+owner.UUID())
	}
	return directories
}

// IsOutside is isOutsideResourceDirectory(). A path that cannot be resolved counts as outside.
func (f *File) IsOutside() bool {
	directories := f.Directories()
	path, err := dockerconf.NormalizePath(dockerconf.StoragePath(directories[0], f.FsPath))
	if err != nil || strings.HasPrefix(path, "~") {
		return true
	}
	for _, directory := range directories {
		if path == directory || strings.HasPrefix(path, directory+"/") {
			return false
		}
	}
	return true
}

// IsReadOnly is isReadOnlyVolume(): the Compose file mounts the storage with "ro".
func (f *File) IsReadOnly() (bool, error) {
	if !f.hasCompose() {
		return false, nil
	}
	if f.Owner.Model.Type == "application" {
		state, err := composestore.LoadApplication(f.unit, f.Owner)
		if err != nil {
			return false, err
		}
		for _, file := range state.State.Files {
			if int64(file.ID) == f.ID {
				return state.State.IsReadOnlyFile(file), nil
			}
		}
		return false, nil
	}
	state, err := composestore.LoadService(f.unit, f.Owner)
	if err != nil {
		return false, err
	}
	if part := state.Part(f.Resource); part != nil {
		for _, file := range part.Files {
			if int64(file.ID) == f.ID {
				return state.State.IsReadOnlyFile(part, file, apiwrite.Int(f.Owner.Raw("compose_parsing_version")) >= 4), nil
			}
		}
	}
	return false, nil
}

// server is the main server of the resource, or nil.
func (f *File) server() (*int64, error) {
	owner, err := envvars.OwnerOf(f.unit, f.Owner)
	if err != nil {
		return nil, err
	}
	return owner.Server, nil
}
