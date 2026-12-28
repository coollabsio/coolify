package deploy

import (
	"errors"
	"fmt"
	"strings"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/remote"
	"app/internal/storages"
	"app/models"
)

// previewCopy is PREVIEW_REPOSITORY_FILE_COPY_SCRIPT. The containers of the preview can write to the mount folder while
// it runs, so the script never writes through a symbolic link there.
const previewCopy = `merge() { here=$(pwd -P); find "$1" -mindepth 1 -maxdepth 1 ! -type d -exec cp -a --remove-destination {} . \; || return 1; for entry in "$1"/* "$1"/.[!.]* "$1"/..?*; do [ -d "$entry" ] && [ ! -L "$entry" ] || continue; name=${entry##*/}; if [ -L "./$name" ] || { [ -e "./$name" ] && [ ! -d "./$name" ]; }; then rm -f "./$name"; fi; [ -d "./$name" ] || mkdir "./$name" || return 1; (cd -P "./$name" && [ "$(pwd -P)" = "$here/$name" ] && merge "$entry") || { echo "$here/$name is a symbolic link" >&2; return 1; }; done; }; [ -e "$src" ] && [ ! -L "$src" ] || exit 0; real=$(readlink -f "$src") && root=$(readlink -f "$base") || exit 0; case "$real" in "$root"/*) ;; *) exit 0 ;; esac; if [ -L "$dest" ]; then rm -f "$dest"; fi; if [ -d "$src" ]; then if [ -e "$dest" ] && [ ! -d "$dest" ]; then exit 0; fi; mkdir -p "$dest" && cd -P "$dest" && merge "$real"; else if [ -d "$dest" ]; then rmdir "$dest" 2>/dev/null || exit 0; fi; mkdir -p "${dest%/*}" && cp -f --remove-destination "$src" "$dest"; fi`

const withoutForeignLinks = `root=$1; shift; for link; do case "$(readlink -f "$link")" in "$root"|"$root"/*) ;; *) rm -f "$link" ;; esac; done`

// placeOf gives the files that resolve the storages with a variable in their source.
func (d *deployment) placeOf(composeFile string) storages.Deployment {
	workdir := storages.Workdir(d.application)
	place := storages.Deployment{ComposeFile: composeFile, ProjectDirectory: workdir, EnvFile: workdir + "/.env"}
	if !d.preserveRepository && !d.setting.IsRawComposeDeploymentEnabled {
		place.ProjectDirectory = d.workdir
	}
	return place
}

// fileStorages reads the file storages of the application.
func (d *deployment) fileStorages() (volumes []*apiwrite.Record) {
	d.tx(func(u *apiwrite.Unit) (err error) {
		volumes, err = u.List("local_file_volume", "id", "resource_type=$1 AND resource_id=$2", d.application.Model.Class, d.application.ID())
		return err
	})
	return volumes
}

// storageFiles gives the commands for the file storages on the server of the application.
func (d *deployment) storageFiles(pullRequest int64, place storages.Deployment) (files dockerconf.Files) {
	place.PullRequest = pullRequest
	d.tx(func(u *apiwrite.Unit) (err error) {
		files, err = storages.ForDeployment(u, d.application.ID(), d.mainServer.Server, place)
		return err
	})
	return files
}

// storageWarning logs an error of a storage. It does not stop the deployment: Docker Compose still starts the containers.
func (d *deployment) storageWarning(volume *apiwrite.Record, err error) {
	if err == nil {
		return
	}
	if d.ctx.Err() != nil {
		d.throw(err)
	}
	d.warn("%s", "Warning: Could not prepare storage for "+volume.Text("mount_path")+": "+err.Error())
}

// writeConfigurations is write_deployment_configurations().
func (d *deployment) writeConfigurations(initializeStorage bool) {
	if d.preserveRepository && !d.workdirOutsideRepository {
		d.onMainServer(func() {
			d.cmd("mkdir -p "+d.configurationDir, "docker cp "+d.uuid+":"+d.workdir+"/. "+d.configurationDir)
			d.removeForeignLinks()
			d.copyRepositoryFilesToPreview()
		})
	}
	composeFile := ""
	if d.generatedCompose != "" {
		d.onMainServer(func() { composeFile = d.writeComposeFile(initializeStorage) })
	}
	if d.preserveRepository && !initializeStorage {
		d.restoreStorages(composeFile)
	}
}

func (d *deployment) writeComposeFile(initializeStorage bool) string {
	name := withPreviewSuffix("docker-compose", d.pullRequest) + ".yaml"
	if d.pullRequest != 0 {
		d.composeLocation = "/" + name
	}
	d.tx(func(u *apiwrite.Unit) error { return models.Refresh(u.Ctx, d.row) })
	readme := "Resource name: " + apiwrite.Sanitize(d.application.Text("name")) + "\nLatest Deployment Date: "
	if d.row.UpdatedAt != nil {
		readme += d.row.UpdatedAt.Format("2006-01-02 15:04:05.999999")
	}
	directory := d.configurationDir
	file := directory + "/" + name
	d.run(
		command{text: "mkdir -p " + directory},
		// "docker cp" can copy symbolic links of the repository to these names.
		command{text: "rm -f " + file + " " + directory + "/README.md", hidden: true},
		command{text: "tee " + file + " > /dev/null", input: &d.generatedCompose},
		command{text: "echo '" + readme + "' | tee " + directory + "/README.md > /dev/null"},
	)
	if initializeStorage && d.buildPack == "dockercompose" {
		d.initializeStorages(d.placeOf(file))
	}
	return file
}

func (d *deployment) initializeStorages(place storages.Deployment) {
	d.inspectRepositoryFiles(place)
	d.writeMissingContentFiles(place.ComposeFile, place.ProjectDirectory, place.EnvFile)
	files := d.storageFiles(d.fileStoragePullRequest(), place)
	for _, volume := range d.fileStorages() {
		if yes(volume, "is_host_file") || !yes(volume, "pending_initialization") && d.pullRequest == 0 &&
			(!d.preserveRepository || yes(volume, "is_based_on_git") || yes(volume, "is_directory")) {
			continue
		}
		d.storageWarning(volume, d.initializeStorage(files, volume))
	}
	if d.pullRequest != 0 || d.setting.IsRawComposeDeploymentEnabled {
		return
	}
	for _, volume := range d.fileStorages() {
		d.storageWarning(volume, d.pinStorage(files, volume))
	}
}

// initializeStorage is initializeOnServer().
func (d *deployment) initializeStorage(files dockerconf.Files, volume *apiwrite.Record) error {
	// A preview does not change a file that is on the server already.
	if d.pullRequest != 0 && !d.preserveRepository {
		path, err := files.Resolve(d.ctx, volume)
		if err != nil {
			return err
		}
		states, err := files.States(d.ctx, path)
		if err != nil || states[0] != "missing" {
			return err
		}
	}
	if err := d.saveStorage(files, volume); err != nil || !yes(volume, "pending_initialization") {
		return err
	}
	return d.Write.InTx(d.ctx, func(u *apiwrite.Unit) error {
		if err := volume.Set("pending_initialization", false); err != nil {
			return err
		}
		return u.SaveQuietly(volume)
	})
}

// saveStorage is saveStorageOnServer(). A file on the server at the place of a directory changes the storage to a file.
func (d *deployment) saveStorage(files dockerconf.Files, volume *apiwrite.Record) error {
	content, err := files.Save(d.ctx, volume)
	if err != nil || content == nil {
		return err
	}
	if err := volume.Fill(apiwrite.M("content", *content, "is_directory", false)); err != nil {
		return err
	}
	if err := d.Write.InTx(d.ctx, func(u *apiwrite.Unit) error { return u.Save(volume) }); err != nil || yes(volume, "pending_initialization") {
		return err
	}
	return errors.New("The following file is a file on the server, but you are trying to mark it as a directory. Please delete the file on the server or mark it as directory.")
}

// pinStorage is pinComposeHostPath(): later deployments mount the same path, also when the variable changes, so the data
// never moves without the user.
func (d *deployment) pinStorage(files dockerconf.Files, volume *apiwrite.Record) error {
	if yes(volume, "is_host_file") || !strings.Contains(volume.Text("fs_path"), "$") {
		return nil
	}
	path, mounted, err := files.Bind(d.ctx, volume)
	if err != nil || !mounted {
		return err
	}
	return d.Write.InTx(d.ctx, func(u *apiwrite.Unit) error {
		if err := errors.Join(volume.Set("fs_path", path), volume.Set("variable_fs_path", nil)); err != nil {
			return err
		}
		return u.SaveQuietly(volume)
	})
}

// inspectRepositoryFiles is inspectComposeRepositoryFiles(): a storage has the type of its file in the repository, which
// is at its place already.
func (d *deployment) inspectRepositoryFiles(place storages.Deployment) {
	if !d.preserveRepository {
		return
	}
	base := storages.Workdir(d.application)
	files := d.storageFiles(0, place)
	for _, volume := range d.fileStorages() {
		if yes(volume, "is_host_file") {
			continue
		}
		path, err := files.Resolve(d.ctx, volume)
		if err != nil {
			d.storageWarning(volume, err)
			continue
		}
		inside, found := strings.CutPrefix(path, base+"/")
		if !found {
			continue
		}
		d.toBuildServer()
		changed := d.takeRepositoryType(volume, "stat -c '%F' -- "+remote.Quote(d.workdir+"/"+inside))
		if d.useBuildServer {
			d.server = d.mainServer
		}
		if !changed {
			continue
		}
		d.check(volume.Set("pending_initialization", false))
		d.tx(func(u *apiwrite.Unit) error { return u.Save(volume) })
	}
}

// takeRepositoryType sets the type that stat gives for the file in the repository, without saving it.
func (d *deployment) takeRepositoryType(volume *apiwrite.Record, stat string) (changed bool) {
	key := fmt.Sprintf("file_stat_%d", volume.ID())
	d.run(command{text: d.inHelper(stat), hidden: true, ignoreErrors: true, save: key})
	isDirectory := yes(volume, "is_directory")
	switch found := d.savedText(key); {
	case found == "directory" && !isDirectory:
		d.check(volume.Fill(apiwrite.M("is_directory", true, "content", nil)))
	case found == "regular file" && isDirectory:
		d.check(volume.Fill(apiwrite.M("is_directory", false, "is_based_on_git", true)))
	default:
		return false
	}
	return true
}

// syncPreservedStorageTypes is syncPreservedStorageTypesWithRepository(). A preview has the code of its pull request, so
// it changes only its own copy on the server, and never the row.
func (d *deployment) syncPreservedStorageTypes() {
	if !d.preserveRepository {
		return
	}
	pullRequest := d.fileStoragePullRequest()
	files := d.storageFiles(pullRequest, storages.Deployment{})
	for _, volume := range d.fileStorages() {
		if volume.Raw("compose_status") == "detached" || d.pullRequest != 0 && !dockerconf.HasPreviewCopy(volume, pullRequest) {
			continue
		}
		path := strings.ReplaceAll(volume.Text("fs_path"), storages.Workdir(d.application), d.workdir)
		if !d.takeRepositoryType(volume, "stat -c '%F' "+remote.Quote(path)) {
			continue
		}
		if d.pullRequest == 0 {
			d.tx(func(u *apiwrite.Unit) error { return u.Save(volume) })
		}
		d.check(files.Delete(d.ctx, volume))
		d.check(d.saveStorage(files, volume))
	}
}

// restoreStorages is restoreFileStoragesAfterRepositoryCopy(): the copy of the repository can replace a file storage, and
// the Compose file that gives its path.
func (d *deployment) restoreStorages(composeFile string) {
	workdir := storages.Workdir(d.application)
	files := d.storageFiles(d.fileStoragePullRequest(), storages.Deployment{ComposeFile: composeFile, ProjectDirectory: workdir, EnvFile: workdir + "/.env"})
	for _, volume := range d.fileStorages() {
		if !yes(volume, "is_host_file") && !yes(volume, "is_based_on_git") && !yes(volume, "is_directory") {
			d.storageWarning(volume, d.saveStorage(files, volume))
		}
	}
}

// removeForeignLinks is removeLinksOutOfPreviewFolder(). Docker Compose mounts the files that the Compose file names, and
// "docker cp" copies symbolic links, so a fork could mount files of the server.
func (d *deployment) removeForeignLinks() {
	if !d.previewMayComeFromFork() {
		return
	}
	// The sudo parser of a server without root changes nothing in one script without arguments.
	d.run(command{text: "sh -c " + remote.Quote("dir="+remote.Quote(d.configurationDir)+`; root=$(readlink -f "$dir") && [ "$root" != / ] || exit 1; find "$dir" -type l -exec sh -c `+
		remote.Quote(withoutForeignLinks)+` sh "$root" {} +`), hidden: true})
}

// copyRepositoryFilesToPreview is copyRepositoryFilesToPreviewMounts(): the preview mounts its own "-pr-N" copies of the
// file storages, so they get the files of the pull request.
func (d *deployment) copyRepositoryFilesToPreview() {
	if d.pullRequest == 0 {
		return
	}
	workdir, pullRequest := storages.Workdir(d.application), d.fileStoragePullRequest()
	for _, volume := range d.fileStorages() {
		inside, found := strings.CutPrefix(dockerconf.StoragePath(workdir, volume.Text("fs_path")), workdir+"/")
		if !found || yes(volume, "is_host_file") || !dockerconf.HasPreviewCopy(volume, pullRequest) {
			continue
		}
		variables := "base=" + remote.Quote(d.configurationDir) + "; src=" + remote.Quote(d.configurationDir+"/"+inside) +
			"; dest=" + remote.Quote(dockerconf.PreviewStoragePath(workdir, volume, pullRequest)) + "; "
		d.run(command{text: "sh -c " + remote.Quote(variables+previewCopy), hidden: true})
	}
}
