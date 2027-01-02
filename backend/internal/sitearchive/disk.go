package sitearchive

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	"app/internal/outbound"
	"app/internal/sqltext"
	"go.laravel.com/crypt"
)

// Disk deletes archives together with their copies in the upload storage.
type Disk struct {
	DB   *sqltext.DB
	Key  *crypt.Encrypter
	HTTP *outbound.Client
}

// storage finds an upload storage of the instance (root team). It is nil when it is gone.
func (d Disk) storage(ctx context.Context, id int64) (*outbound.Storage, error) {
	var found bool
	if err := d.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM s3_storages WHERE id=$1 AND type='s3' AND team_id=0)", id).Scan(&found); err != nil || !found {
		return nil, err
	}
	storage, err := outbound.LoadStorage(ctx, d.DB, d.Key, id)
	return &storage, err
}

// DeleteStaged is deleteStagedUpload(): it deletes the directory of an upload and its object.
func (d Disk) DeleteStaged(ctx context.Context, team int64, directory string) error {
	d.deleteObject(ctx, team, directory+"/s3.json")
	return os.RemoveAll(directory)
}

// DeleteDeployment is deleteDeploymentArchive() for a deployment that nothing runs any more.
func (d Disk) DeleteDeployment(ctx context.Context, team int64, application, deployment string) error {
	upload, err := OfDeployment(application, deployment)
	if err != nil {
		return err
	}
	var storage *outbound.Storage
	if upload.Object != nil {
		if storage, err = d.storage(ctx, upload.Object.Storage); err != nil {
			log.Print("Could not find the S3 storage of a static site archive.")
		}
	}
	return upload.Delete(ctx, d.HTTP, team, storage)
}

// deleteObject deletes the S3 object of a reference. A storage that cannot be
// reached does not stop the cleanup, because the bucket rule deletes the object later.
func (d Disk) deleteObject(ctx context.Context, team int64, path string) {
	var object reference
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &object) != nil || !strings.HasPrefix(object.Key, fmt.Sprintf("%sstatic-archives/%d/", prefix, team)) {
		return
	}
	storage, err := d.storage(ctx, object.Storage)
	if err == nil && storage != nil {
		_, err = d.HTTP.S3(ctx, *storage, "DeleteObject", object.Key, nil, nil)
	}
	if err != nil {
		log.Print("Could not delete a static site archive from S3 storage.")
	}
}
