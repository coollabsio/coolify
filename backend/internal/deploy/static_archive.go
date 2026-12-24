package deploy

import (
	"errors"
	"regexp"
	"strconv"

	"app/internal/backupstorage"
	"app/internal/remote"
	"app/internal/sitearchive"
)

var siteVersion = regexp.MustCompile(`^[0-9a-f]{40}$`)

// finally is try { step() } finally { cleanup() }.
func finally(step, cleanup func()) {
	panicked := capture(step)
	if _, killed := panicked.(aborted); killed {
		panic(panicked)
	}
	cleanup()
	if panicked != nil {
		panic(panicked)
	}
}

// deployStaticArchive is deploy_static_archive(). The deployment of an upload has its own archive and always builds. Any
// other deployment runs the image of the version.
func (d *deployment) deployStaticArchive() {
	if d.pullRequest != 0 {
		throw(failure("Preview deployments are not available for sites deployed from an uploaded archive."))
	}
	if !siteVersion.MatchString(d.commit) {
		throw(failure("No site archive was uploaded yet. Upload a .tar, .tar.gz, or .tgz archive to deploy the site."))
	}
	upload, err := sitearchive.OfDeployment(d.application.UUID(), d.uuid)
	d.check(err)
	var storage *backupstorage.Storage
	if upload.Object != nil {
		found, err := backupstorage.Load(d.ctx, d.Deps, "id", "id=$1 AND type='s3' AND team_id=0", upload.Object.Storage)
		d.check(err)
		if len(found) > 0 {
			storage = found[0]
		}
	}
	remove := func() {
		if storage == nil {
			d.check(upload.Delete(d.ctx, d.HTTP, d.team, nil))
		} else {
			d.check(upload.Delete(d.ctx, d.HTTP, d.team, &storage.Storage))
		}
	}
	if upload.Object != nil && storage == nil {
		remove()
		throw(failure("The S3 storage of the site archive was deleted. Upload the archive again."))
	}
	if !upload.HasFile() && upload.Object == nil {
		d.runStaticArchiveImage()
		return
	}
	finally(func() {
		d.toBuildServer()
		d.line("%s", "Starting deployment of site version "+d.commit[:7]+" to "+d.server.Name+".")
		d.prepareBuilder(true)
		d.generateImageNames()
		d.validateEnvironmentVariableKeys(true)
		d.createWorkdir()
		if upload.Object != nil {
			d.extractFromStorage(storage, *upload.Object)
		} else {
			d.extractFile(upload.Path)
		}
	}, remove)
	d.generateComposeFile()
	d.saveBuildtimeEnvironment(nil)
	d.buildStaticImage()
	d.release()
}

func (d *deployment) runStaticArchiveImage() {
	d.toBuildServer()
	d.line("%s", "Starting site version "+d.commit[:7]+" on "+d.server.Name+".")
	d.prepareBuilder(true)
	d.generateImageNames()
	d.findImage()
	if !filled(d.saved["local_image_found"]) {
		throw(failure("This site version is no longer on the server. Upload the archive again."))
	}
	d.line("%s", "Image found ("+d.productionImageName+"). Build step skipped.")
	d.skipBuild = true
	d.generateComposeFile()
	d.release()
}

func (d *deployment) helperArchive() string { return "/artifacts/static-archive-" + d.uuid }

// extract unpacks the archive in the helper container.
func (d *deployment) extract(archive sitearchive.Archive) []command {
	return []command{
		{text: d.inHelper(archive.ExtractCommand(d.helperArchive(), d.workdir)), hidden: true},
		{text: d.inHelper("chmod -R u+rwX,go+rX " + remote.Quote(d.workdir)), hidden: true},
	}
}

// extractFromStorage is extract_static_archive_from_s3(). The helper container downloads the archive with a presigned
// URL. The archive was checked when it was published, so it must still have the same content.
func (d *deployment) extractFromStorage(storage *backupstorage.Storage, object sitearchive.Object) {
	d.line("%s", "Downloading the site archive ("+strconv.Itoa(object.Files)+" files) from S3 storage "+storage.Name+" to "+d.server.Name+".")
	target := remote.Quote(d.helperArchive())
	finally(func() {
		if storage.Unreadable {
			throw(&exception{class: `Illuminate\Contracts\Encryption\DecryptException`, message: "The payload is invalid."})
		}
		transfer := backupstorage.Transfer{Deps: d.Deps, Storage: storage, Server: d.server.Server, Container: d.uuid}
		download, err := transfer.CurlDownload(d.ctx, object.Key, d.helperArchive())
		d.check(err)
		d.run(append([]command{
			{text: download, hidden: true},
			{text: d.inHelper(`test "$(sha256sum ` + target + ` | cut -c1-40)" = ` + remote.Quote(object.SHA) +
				` || { echo "The site archive in the S3 storage changed after it was uploaded. Upload it again." >&2; exit 1; }`), hidden: true},
		}, d.extract(object.Archive)...)...)
	}, func() {
		d.run(command{text: d.inHelper("rm -f " + target + " /tmp/s3-transfer.curl"), hidden: true, ignoreErrors: true})
	})
}

// extractFile is extract_static_archive().
func (d *deployment) extractFile(path string) {
	archive, err := sitearchive.InspectFile(path)
	if refused, ok := errors.AsType[*sitearchive.Refused](err); ok {
		throw(failure("The uploaded site archive is not valid: %s", refused.Message))
	}
	d.check(err)
	d.line("%s", "Copying the site archive ("+strconv.Itoa(archive.Files)+" files) to "+d.server.Name+".")
	onServer := "/tmp/coolify-static-" + d.uuid
	finally(func() {
		_, err := d.Remote.Upload(d.ctx, d.server.Server, path, onServer, remote.Opts{})
		d.check(err)
		d.run(append([]command{{text: "docker cp " + remote.Quote(onServer) + " " + remote.Quote(d.uuid+":"+d.helperArchive()), hidden: true}}, d.extract(archive)...)...)
	}, func() {
		d.run(
			command{text: "rm -f " + remote.Quote(onServer), hidden: true, ignoreErrors: true},
			command{text: d.inHelper("rm -f " + remote.Quote(d.helperArchive())), hidden: true, ignoreErrors: true},
		)
	})
}
