package sitearchive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"app/internal/outbound"
	"app/internal/remote"
)

// Object is an archive in an S3 storage. Publish() checked it.
type Object struct {
	Storage int64 // ID of the row in s3_storages.
	Key     string
	Archive
}

// Upload is the archive of one deployment: a file on the disk of Coolify, or an object in an S3 storage. A deployment
// without an upload has none.
type Upload struct {
	Path   string
	Object *Object
}

// OfDeployment is deploymentArchive() and deploymentS3Archive().
func OfDeployment(application, deployment string) (Upload, error) {
	upload := Upload{Path: filepath.Join(remote.ConfigFromEnv().StorageDir, "app/applications", application, "static-archives", deployment)}
	raw, err := os.ReadFile(upload.Path + ".json")
	if errors.Is(err, fs.ErrNotExist) {
		return upload, nil
	}
	if err != nil {
		return upload, err
	}
	var object *inspected
	if json.Unmarshal(raw, &object) == nil && object != nil {
		upload.Object = &Object{object.Storage, object.Key, object.Archive}
	}
	return upload, nil
}

// HasFile tells that the archive is on the disk of Coolify.
func (u Upload) HasFile() bool { return exists(u.Path) }

// Delete is deleteDeploymentArchive(). storage is the one of the object, or nil when it is gone. A storage that cannot
// be reached does not stop the cleanup, because the bucket rule deletes the object later.
func (u Upload) Delete(ctx context.Context, client *outbound.Client, team int64, storage *outbound.Storage) error {
	if u.Object != nil && storage != nil && strings.HasPrefix(u.Object.Key, fmt.Sprintf("%sstatic-archives/%d/", prefix, team)) {
		if _, err := client.S3(ctx, *storage, "DeleteObject", u.Object.Key, nil, nil); err != nil {
			log.Print("Could not delete a static site archive from S3 storage.")
		}
	}
	for _, path := range []string{u.Path, u.Path + ".json"} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// ExtractCommand unpacks the archive into a directory.
func (a Archive) ExtractCommand(archive, directory string) string {
	compressed := ""
	if a.Gzip {
		compressed = "z"
	}
	command := "tar -x" + compressed + "f " + remote.Quote(archive) + " -C " + remote.Quote(directory) +
		" --no-same-owner --no-same-permissions --exclude=__MACOSX --exclude=.DS_Store"
	if a.Strip > 0 {
		command += " --strip-components=" + strconv.Itoa(a.Strip)
	}
	return command
}
