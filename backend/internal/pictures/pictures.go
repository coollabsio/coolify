// Package pictures stores the avatars of users and teams and the icons of projects, as AvatarStorageService does.
package pictures

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg" // The formats that image.DecodeConfig reads.
	_ "image/png"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/remote"
)

// Text is a RuntimeException with a message for the user.
type Text string

func (t Text) Error() string { return string(t) }

const unavailable = Text("The configured S3 storage is not available.")

// disk is the images disk of the Coolify host, or an S3 storage.
type disk struct {
	u  *apiwrite.Unit
	s3 *outbound.Storage
}

func open(u *apiwrite.Unit, kind string, storage any) (disk, error) {
	if kind != "s3" {
		return disk{u: u}, nil
	}
	usable, err := u.Exists("s3_storages WHERE id=$1 AND type='s3' AND is_usable", apiwrite.Int(storage))
	if err == nil && !usable {
		err = unavailable
	}
	if err != nil {
		return disk{}, err
	}
	loaded, err := outbound.LoadStorage(u.Ctx, u.DB, u.Crypt, apiwrite.Int(storage))
	return disk{u, &loaded}, err
}

// local is the file of a stored path. A path that leaves the images directory is refused.
func local(path string) (string, error) {
	path = strings.TrimLeft(path, "/")
	if !filepath.IsLocal(path) {
		return "", errors.New("the path of the picture is not valid")
	}
	return filepath.Join(remote.ConfigFromEnv().StorageDir, "app", "images", path), nil
}

func (d disk) get(path string) ([]byte, error) {
	if d.s3 != nil {
		response, err := d.u.HTTP.S3(d.u.Ctx, *d.s3, "GetObject", path, nil, nil)
		if missing, ok := errors.AsType[*outbound.S3Error](err); ok && missing.Status == http.StatusNotFound {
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
	if err == nil {
		err = makeDirectories(filepath.Dir(file))
	}
	if err == nil {
		err = os.WriteFile(file, contents, 0o600)
	}
	if err == nil {
		own(file)
	}
	return err
}

func (d disk) remove(path string) error {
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

// own gives a new file of a root process to the owner of the directory above it, so that PHP can change it.
func own(path string) {
	info, err := os.Stat(filepath.Dir(path))
	if err != nil || os.Geteuid() != 0 {
		return
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); ok && owner.Uid != 0 {
		_ = os.Lchown(path, int(owner.Uid), int(owner.Gid))
	}
}

// Contents returns the picture of a user, team or project. field is "avatar" or "icon". It is nil without a picture, and
// when the storage or the file is gone.
func Contents(u *apiwrite.Unit, owner *apiwrite.Record, field string) ([]byte, error) {
	path := owner.Text(field + "_path")
	if path == "" || path == "0" {
		return nil, nil
	}
	d, err := open(u, owner.Text(field+"_storage_type"), owner.Raw(field+"_s3_storage_id"))
	if errors.Is(err, unavailable) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return d.get(path)
}

// ErrCompress means that the picture must be scaled down. Only PHP can do that.
var ErrCompress = errors.New("the picture must be compressed")

const (
	largest     = 5120 << 10
	mostPixels  = 6000
	keptAsItIs  = 256
	sniffLength = 512
)

// Check applies AvatarStorageService::UPLOAD_RULES to an upload, or to nil when the form has no file. The browser sends a
// small JPEG, which is stored as it is. For another valid picture the error is ErrCompress.
func Check(field string, upload *apiwrite.File) (contents []byte, errs *apiwrite.Errors, err error) {
	errs = apiwrite.NewErrors()
	if upload == nil {
		errs.Add(field, "The "+strings.ReplaceAll(field, "_", " ")+" field is required.")
		return nil, errs, nil
	}
	if contents, err = os.ReadFile(upload.Path); err != nil {
		return nil, nil, err
	}
	kind := http.DetectContentType(contents[:min(len(contents), sniffLength)])
	if !slices.Contains([]string{"image/jpeg", "image/png"}, kind) {
		// PHP knows more formats, so it decides about the others.
		if strings.HasPrefix(kind, "image/") || strings.HasPrefix(kind, "text/xml") {
			return nil, nil, ErrCompress
		}
		errs.Add(field, "The "+field+" field must be an image.")
		errs.Add(field, "The "+field+" field must be a file of type: jpg, jpeg, png, webp.")
	}
	if len(contents) > largest {
		errs.Add(field, "The "+field+" field must not be greater than 5120 kilobytes.")
	}
	size, _, failure := image.DecodeConfig(bytes.NewReader(contents))
	if failure != nil && !errs.Any() {
		return nil, nil, ErrCompress
	}
	if failure != nil || size.Width > mostPixels || size.Height > mostPixels {
		errs.Add(field, "The "+field+" field has invalid image dimensions.")
	}
	if errs.Any() {
		return nil, errs, nil
	}
	if kind != "image/jpeg" || size.Width > keptAsItIs || size.Height > keptAsItIs {
		return nil, nil, ErrCompress
	}
	return contents, errs, nil
}

// Store saves a picture that Check returned, in the storage that the instance uses for pictures. label is the name of the
// picture in the error.
func Store(u *apiwrite.Unit, owner *apiwrite.Record, field, path, label string, contents []byte) error {
	settings, err := u.List("instance_settings", "id", "id=0")
	if err != nil {
		return err
	}
	kind, storage := "local", any(nil)
	if len(settings) > 0 && settings[0].Text("avatar_storage_type") == "s3" && apiwrite.Bool(settings[0].Raw("avatar_s3_storage_id")) {
		kind, storage = "s3", settings[0].Raw("avatar_s3_storage_id")
	}
	target, err := open(u, kind, storage)
	if err != nil {
		return err
	}
	if target.put(path, contents) != nil {
		return Text("Unable to store the " + label + ".")
	}
	oldKind, oldStorage, oldPath := owner.Raw(field+"_storage_type"), owner.Raw(field+"_s3_storage_id"), owner.Text(field+"_path")
	owner.SetRaw(field+"_path", path)
	owner.SetRaw(field+"_storage_type", kind)
	owner.SetRaw(field+"_s3_storage_id", storage)
	owner.SetRaw("updated_at", u.Now().UTC().Format("2006-01-02 15:04:05"))
	if err := u.Save(owner); err != nil {
		return err
	}
	if oldPath != "" && (oldKind != any(kind) || oldStorage != storage) {
		old, err := open(u, apiwrite.String(oldKind), oldStorage)
		if err != nil {
			return err
		}
		return old.remove(oldPath)
	}
	return nil
}

// Delete removes the picture. Without force, a storage that is gone is an error.
func Delete(u *apiwrite.Unit, owner *apiwrite.Record, field string, force bool) error {
	if path := owner.Text(field + "_path"); path != "" {
		d, err := open(u, owner.Text(field+"_storage_type"), owner.Raw(field+"_s3_storage_id"))
		if err == nil {
			err = d.remove(path)
		}
		if err != nil && !(force && errors.Is(err, unavailable)) {
			return err
		}
	}
	for _, name := range []string{"_path", "_storage_type", "_s3_storage_id"} {
		owner.SetRaw(field+name, nil)
	}
	return u.Save(owner)
}
