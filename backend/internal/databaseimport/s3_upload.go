package databaseimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"app/internal/live"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

const (
	s3Markers = "upload/s3-imports"
	s3Folder  = "coolify-uploads/database-imports/"
)

var uuidPattern = regexp.MustCompile(`(?i)^[\da-f]{8}-[\da-f]{4}-[\da-f]{4}-[\da-f]{4}-[\da-f]{12}$`)

// S3Upload is DatabaseImportS3Upload: a backup that a browser sends to the upload storage of the instance. A marker file
// describes it until the import has read the object.
type S3Upload struct {
	Team      *int64 `json:"team_id"`
	ID        string `json:"upload_id"`
	Storage   *int64 `json:"storage_id"`
	Key       string `json:"key"`
	Multipart string `json:"multipart_upload_id"` // Empty after the upload is complete.
	Resource  string `json:"resource_uuid"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	marker    string
}

// StaleS3Uploads lists the uploads whose marker is older than the time. root is storage/app.
func StaleS3Uploads(root *os.Root, before time.Time) ([]S3Upload, error) {
	var stale []S3Upload
	err := fs.WalkDir(root.FS(), s3Markers, func(file string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) || err == nil && info.ModTime().Unix() >= before.Unix() {
			return nil
		}
		if err != nil {
			return err
		}
		raw, err := root.ReadFile(file)
		if err != nil {
			return err
		}
		if upload := readMarker(file, raw); upload != nil {
			stale = append(stale, *upload)
		}
		return nil
	})
	return stale, err
}

// readMarker is nil for a marker that is not valid. The storage has other uploads too, so a marker is valid only for an object of
// its own team.
func readMarker(file string, raw []byte) *S3Upload {
	upload := &S3Upload{marker: file}
	if json.Unmarshal(raw, upload) != nil || upload.Team == nil || upload.Storage == nil || !uuidPattern.MatchString(upload.ID) ||
		file != path.Join(s3Markers, fmt.Sprint(*upload.Team), upload.ID+".json") || !strings.HasPrefix(upload.Key, fmt.Sprintf("%s%d/", s3Folder, *upload.Team)) {
		return nil
	}
	return upload
}

// Discard deletes the object and then the marker. A storage that cannot be reached keeps the marker for the next cleanup.
func (s S3Upload) Discard(ctx context.Context, d *live.Deps, root *os.Root) {
	if err := s.deleteObject(ctx, d); err != nil {
		log.Printf("cannot delete the uploaded database backup %s", s.ID)
		return
	}
	if err := root.Remove(s.marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("cannot delete the marker of the uploaded database backup %s", s.ID)
	}
}

func (s S3Upload) deleteObject(ctx context.Context, d *live.Deps) error {
	storage, found, err := s.storage(ctx, d)
	if err != nil || !found {
		return err
	}
	if phpvalue.Trim(s.Multipart) != "" {
		if _, err := d.HTTP.S3(ctx, storage, "AbortMultipartUpload", s.Key, []outbound.Pair{{Name: "uploadId", Value: s.Multipart}}, nil); err != nil {
			return err
		}
	}
	_, err = d.HTTP.S3(ctx, storage, "DeleteObject", s.Key, nil, nil)
	return err
}

// storage is the upload storage of the instance that has the object, also when it is not selected any more.
func (s S3Upload) storage(ctx context.Context, d *live.Deps) (storage outbound.Storage, found bool, err error) {
	if err := d.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM s3_storages WHERE id = $1 AND type = 's3' AND team_id = 0)`, *s.Storage).Scan(&found); err != nil || !found {
		return storage, false, err
	}
	storage, err = outbound.LoadStorage(ctx, d.DB, d.Key, *s.Storage)
	return storage, err == nil, err
}

// ImportLock is the name of the lock that an import holds while it copies an upload to the server.
func ImportLock(database string) string { return importLock(database) }
