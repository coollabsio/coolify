package storages

import (
	"encoding/base64"
	"errors"
	"path"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

// Change sets columns without saving them, and gives the changed fields. The next write of the row has them too: Store, or
// Save when it adopts a file of the server.
func (f *File) Change(values *apiwrite.Map) (changed []string, err error) {
	if f.unsaved == nil {
		if f.unsaved, err = models.Record(f.unit.Ctx, f.LocalFileVolume); err != nil {
			return nil, err
		}
	}
	if err := f.unsaved.Fill(values); err != nil {
		return nil, err
	}
	volume, err := models.Of[models.LocalFileVolume](f.unsaved)
	if err != nil {
		return nil, err
	}
	*f.LocalFileVolume = *volume
	return f.unsaved.ChangedFields(), nil
}

// Store writes the columns of Change.
func (f *File) Store() error {
	rec := f.unsaved
	if rec == nil {
		return nil
	}
	f.unsaved = nil
	return f.unit.Save(rec)
}

// Save is saveStorageOnServer() without a server: each server of the resource gets the storage, and then the first
// error is returned.
func (f *File) Save() error {
	if f.IsHostFile || f.IsDetached() {
		return nil
	}
	servers, err := f.Servers()
	if err != nil {
		return err
	}
	// The rows must not stay locked during the commands.
	if err := f.unit.Commit(); err != nil {
		return err
	}
	var first error
	for _, server := range servers {
		if err := f.saveOn(server); first == nil {
			first = err
		}
	}
	return first
}

func (f *File) saveOn(server *remote.Server) error {
	found, err := f.On(server).Save(f.unit.Ctx, f.LocalFileVolume)
	if err != nil || found == nil {
		return err
	}
	if err := f.store("content", *found, "is_directory", false); err != nil || f.PendingInitialization {
		// A new storage adopts a file that already exists on the server.
		return err
	}
	return errors.New("The following file is a file on the server, but you are trying to mark it as a directory. Please delete the file on the server or mark it as directory.")
}

func (f *File) store(fields ...any) error {
	if _, err := f.Change(apiwrite.M(fields...)); err != nil {
		return err
	}
	return errors.Join(f.Store(), f.unit.Commit())
}

// Refresh is getFilesystemVolumesFromServer() with isInit: it reads which storages of a resource are files or
// directories on its server, and creates the missing ones. owner is the service of a part, and else the resource.
func Refresh(u *apiwrite.Unit, resource, owner *apiwrite.Record) error {
	server, err := New(u, nil, resource, owner).Server()
	if err != nil {
		return err
	}
	volumes, err := models.List[models.LocalFileVolume](u.Ctx, "id", "resource_type=$1 AND resource_id=$2", resource.Model.Class, resource.ID())
	if err != nil {
		return err
	}
	if err := u.Commit(); err != nil {
		return err
	}
	if err := run(u, server, "mkdir -p -- "+remote.Quote(Workdir(owner))+" > /dev/null 2>&1 || true"); err != nil {
		return err
	}
	var files []*File
	var paths []string
	for _, volume := range volumes {
		// The next deployment or start writes a pending storage.
		if volume.IsDetached() || volume.IsHostFile || volume.PendingInitialization {
			continue
		}
		file := New(u, volume, resource, owner)
		// A path that cannot be resolved yet, for example before the Compose file is on the server, is skipped.
		if host, err := file.On(server).Locate(u.Ctx, volume); err == nil {
			files, paths = append(files, file), append(paths, host)
		} else if u.Ctx.Err() != nil {
			return u.Ctx.Err()
		}
	}
	if len(files) == 0 {
		return nil
	}
	states, err := files[0].On(server).States(u.Ctx, paths...)
	if err != nil {
		return err
	}
	for i, file := range files {
		if err := file.refresh(server, paths[i], states[i]); err != nil {
			return err
		}
	}
	return nil
}

func run(u *apiwrite.Unit, server *remote.Server, commands ...string) error {
	_, err := u.Remote.Run(u.Ctx, server, commands, remote.Opts{})
	return err
}

// writable tells whether Coolify can write the storage outside of a deployment. A token with only the write permission
// can save a Compose file, and a container can put a symbolic link into a directory that it mounts.
func (f *File) writable(on dockerconf.Files, host string) bool {
	return !f.IsOutside() && on.StaysInside(f.unit.Ctx, host) == nil
}

func (f *File) refresh(server *remote.Server, host, state string) error {
	on, quoted := f.On(server), remote.Quote(host)
	content, isDirectory := f.Content, f.IsDirectory
	switch state {
	case "file":
		if err := f.store("is_directory", false); err != nil {
			return err
		}
		if !f.IsBasedOnGit && (content != nil || f.IsOutside()) {
			return nil
		}
		found, err := on.Load(f.unit.Ctx, f.LocalFileVolume)
		if err != nil && (f.IsBasedOnGit || f.unit.Ctx.Err() != nil) {
			return err
		}
		if err != nil || found == nil {
			return nil
		}
		return f.store("content", *found, "is_directory", false)
	case "directory", "empty-directory":
		if isDirectory || phpvalue.Trim(content.Text(f.unit.Crypt)) == "" {
			return f.store("content", nil, "is_directory", true)
		}
		// Docker leaves an empty directory when it starts before the file exists. A directory with files stays.
		if state == "empty-directory" && f.writable(on, host) {
			return f.Save()
		}
	case "missing":
		if !isDirectory && content != nil {
			if !f.writable(on, host) {
				return nil
			}
			return run(f.unit, server, "mkdir -p -- "+remote.Quote(path.Dir(host)),
				"echo '"+base64.StdEncoding.EncodeToString([]byte(content.Text(f.unit.Crypt)))+"' | base64 -d | tee -- "+quoted,
				// Readable for a container user that is not root, with any umask of the server.
				"chmod a+rx -- "+quoted)
		}
		if err := f.store("content", nil, "is_directory", true); err != nil {
			return err
		}
		if f.writable(on, host) {
			return run(f.unit, server, "mkdir -p -- "+quoted)
		}
	}
	return nil
}
