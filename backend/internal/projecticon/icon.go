// Package projecticon ports ProjectIconStorageService without the image
// compression: it reads and stores the icon file of a project.
package projecticon

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

var pathSegment = regexp.MustCompile(`\A[a-zA-Z0-9_-]+\z`)

// disk is the local images disk, or an S3 storage.
type disk struct {
	u  *apiwrite.Unit
	s3 *outbound.Storage
}

func open(u *apiwrite.Unit, kind string, storage any) (disk, error) {
	if kind != "s3" {
		return disk{u: u}, nil
	}
	usable, err := models.Exists[models.S3Storage](u.Ctx, "id=$1 AND type='s3' AND is_usable", apiwrite.Int(storage))
	if err != nil {
		return disk{}, err
	}
	if !usable {
		return disk{}, errors.New("The configured S3 storage is not available.")
	}
	loaded, err := outbound.LoadStorage(u.Ctx, u.DB, u.Crypt, apiwrite.Int(storage))
	return disk{u, &loaded}, err
}

func root() string { return filepath.Join(remote.ConfigFromEnv().StorageDir, "app", "images") }

// local is a path below the images directory. filepath.IsLocal refuses a stored path that leaves it.
func local(path string) (string, error) {
	path = strings.TrimLeft(path, "/")
	if !filepath.IsLocal(path) {
		return "", errors.New("the icon path is not valid")
	}
	return filepath.Join(root(), path), nil
}

func (d disk) get(path string) ([]byte, error) {
	if d.s3 != nil {
		response, err := d.u.HTTP.S3(d.u.Ctx, *d.s3, "GetObject", path, nil, nil)
		if missing, ok := errors.AsType[*outbound.S3Error](err); ok && missing.Status == 404 {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return response.Body, nil
	}
	file, err := local(path)
	if err != nil {
		return nil, err
	}
	contents, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return contents, err
}

func (d disk) put(path string, contents []byte) error {
	if d.s3 != nil {
		_, err := d.u.HTTP.S3(d.u.Ctx, *d.s3, "PutObject", path, nil, contents)
		return err
	}
	file, err := local(path)
	if err != nil {
		return err
	}
	if err := makeDirectories(filepath.Dir(file)); err != nil {
		return err
	}
	if err := os.WriteFile(file, contents, 0o600); err != nil {
		return err
	}
	own(file)
	return nil
}

func (d disk) delete(path string) error {
	if d.s3 != nil {
		_, err := d.u.HTTP.S3(d.u.Ctx, *d.s3, "DeleteObject", path, nil, nil)
		return err
	}
	file, err := local(path)
	if err == nil {
		if err = os.Remove(file); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
	}
	return err
}

func makeDirectories(directory string) error {
	if _, err := os.Stat(directory); err == nil {
		return nil
	}
	if err := makeDirectories(filepath.Dir(directory)); err != nil {
		return err
	}
	if err := os.Mkdir(directory, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	own(directory)
	return nil
}

// own gives a new file of a root process to the owner of the directory above it, so PHP can still change it.
func own(path string) {
	info, err := os.Stat(filepath.Dir(path))
	if err != nil || os.Geteuid() != 0 {
		return
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); ok && owner.Uid != 0 {
		_ = os.Lchown(path, int(owner.Uid), int(owner.Gid))
	}
}

func storageID(project *models.Project) any {
	if project.IconS3StorageID == nil {
		return nil
	}
	return *project.IconS3StorageID
}

// Contents is projectContents(). It is nil when the project has no icon, or when the file does not exist.
func Contents(u *apiwrite.Unit, project *models.Project) ([]byte, error) {
	path := phpvalue.OrEmpty(project.IconPath)
	if path == "" {
		return nil, nil
	}
	d, err := open(u, phpvalue.OrEmpty(project.IconStorageType), storageID(project))
	if err != nil {
		return nil, err
	}
	return d.get(path)
}

// Store is storeProjectContents(): it saves an icon that is already a compressed JPEG.
func Store(u *apiwrite.Unit, project *models.Project, contents []byte) error {
	settings, err := models.Find[models.InstanceSettings](u.Ctx, 0)
	if err != nil {
		return err
	}
	kind, storage := "local", any(nil)
	if settings != nil && settings.AvatarStorageType == "s3" && settings.AvatarS3StorageID != nil && *settings.AvatarS3StorageID != 0 {
		kind, storage = "s3", *settings.AvatarS3StorageID
	}
	target, err := open(u, kind, storage)
	if err != nil {
		return err
	}
	// The uuid is a path segment, so it must not leave the project-icons directory.
	if !pathSegment.MatchString(project.UUID) {
		return errors.New("Unable to store the project icon: the project UUID is not valid.")
	}
	path := "project-icons/" + project.UUID + "/icon.jpg"
	if err := target.put(path, contents); err != nil {
		return errors.New("Unable to store the project icon.")
	}
	oldKind, oldStorage, oldPath := phpvalue.OrEmpty(project.IconStorageType), storageID(project), phpvalue.OrEmpty(project.IconPath)
	if err := models.Update(u.Ctx, project, apiwrite.M("icon_path", path, "icon_storage_type", kind, "icon_s3_storage_id", storage)); err != nil {
		return err
	}
	if oldPath != "" && (oldKind != kind || oldStorage != storage) {
		old, err := open(u, oldKind, oldStorage)
		if err != nil {
			return err
		}
		return old.delete(oldPath)
	}
	return nil
}
