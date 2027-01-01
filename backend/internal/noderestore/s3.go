package noderestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/databaseimport"
	"app/internal/outbound"
	"app/models"
)

var safeS3Key = regexp.MustCompile(`^[A-Za-z0-9._\-/]+$`)

// S3StorageFor loads an S3 storage of the team of the database.
func S3StorageFor(ctx context.Context, w *models.NodeWorkload, storageID int64) (*models.S3Storage, error) {
	storage, err := models.FirstOwned[models.S3Storage](ctx, w.TeamID, "", "id=$2", storageID)
	if err != nil {
		return nil, err
	}
	if storage == nil || storage.Type != "s3" {
		return nil, fail(http.StatusBadRequest, "Select an S3 storage of the team of the database.")
	}
	return storage, nil
}

// ValidateS3Key checks the key and the access to files outside the backups of this database.
func ValidateS3Key(w *models.NodeWorkload, path string, mayUseTeamCredentials bool) (string, error) {
	key := strings.TrimLeft(strings.TrimSpace(path), "/")
	if key == "" || len(key) > 1024 || !safeS3Key.MatchString(key) || strings.Contains(key, "..") {
		return "", fail(http.StatusBadRequest, "Invalid file path. Path must contain only safe characters (alphanumerics, dots, dashes, underscores, slashes).")
	}
	own := "database-backups/" + strconv.FormatInt(w.TeamID, 10) + "/" + w.UUID + "/"
	if !strings.HasPrefix(key, own) && !mayUseTeamCredentials {
		return "", fail(http.StatusBadRequest, OwnBackupsOnlyMessage)
	}
	return key, nil
}

// S3Key is ImportNodeDatabase::s3Key(). ctx must hold a database reader.
func S3Key(ctx context.Context, w *models.NodeWorkload, storageID int64, path string, mayUseTeamCredentials bool) (*models.S3Storage, string, error) {
	storage, err := S3StorageFor(ctx, w, storageID)
	if err != nil {
		return nil, "", err
	}
	key, err := ValidateS3Key(w, path, mayUseTeamCredentials)
	if err != nil {
		return nil, "", err
	}
	return storage, key, nil
}

func loadS3(ctx context.Context, s *apiwrite.Service, row *models.S3Storage) (outbound.Storage, error) {
	if s == nil || s.DB == nil || s.Crypt == nil {
		return outbound.Storage{}, errors.New("the S3 storage cannot be loaded")
	}
	return outbound.LoadStorage(ctx, s.DB, s.Crypt, row.ID)
}

// S3FileSize checks that a file is in a team S3 storage and returns its size.
func S3FileSize(ctx context.Context, s *apiwrite.Service, row *models.S3Storage, key string) (int64, error) {
	storage, err := loadS3(ctx, s, row)
	if err != nil {
		return 0, fail(http.StatusBadRequest, "The S3 storage cannot be read.")
	}
	head, err := s.HTTP.S3(ctx, storage, "HeadObject", key, nil, nil)
	if err != nil {
		if failure, ok := errors.AsType[*outbound.S3Error](err); ok && failure.Status == http.StatusNotFound {
			return 0, fail(http.StatusUnprocessableEntity, "File not found in the storage. Please check the path.")
		}
		return 0, fail(http.StatusUnprocessableEntity, "The file does not exist in the S3 storage, or Coolify cannot read it.")
	}
	size, err := strconv.ParseInt(head.Header.Get("Content-Length"), 10, 64)
	if err != nil {
		return 0, fail(http.StatusUnprocessableEntity, "The file does not exist in the S3 storage, or Coolify cannot read it.")
	}
	return size, nil
}

// InspectS3Object reads an S3 object and returns its checks, size and SHA-256. Coolify keeps only the first ScanBytes in a
// temporary file.
func InspectS3Object(ctx context.Context, s *apiwrite.Service, w *models.NodeWorkload, row *models.S3Storage, key string) (FileInfo, int64, string, error) {
	storage, err := loadS3(ctx, s, row)
	if err != nil {
		return FileInfo{}, 0, "", fail(http.StatusUnprocessableEntity, "The S3 storage cannot be read.")
	}
	head, err := s.HTTP.S3(ctx, storage, "HeadObject", key, nil, nil)
	if err != nil {
		return FileInfo{}, 0, "", fail(http.StatusUnprocessableEntity, "The file does not exist in the S3 storage, or Coolify cannot read it.")
	}
	size, err := strconv.ParseInt(head.Header.Get("Content-Length"), 10, 64)
	if err != nil || size < 0 {
		return FileInfo{}, 0, "", fail(http.StatusUnprocessableEntity, "The file does not exist in the S3 storage, or Coolify cannot read it.")
	}
	if size == 0 {
		return FileInfo{}, 0, "", fail(http.StatusUnprocessableEntity, "The file in the S3 storage is empty.")
	}
	directory, err := databaseimport.MakeFolder("upload/imports", strconv.FormatInt(w.TeamID, 10), w.UUID, "s3-"+randomHex(6))
	if err != nil {
		return FileInfo{}, 0, "", err
	}
	defer os.RemoveAll(directory)
	prefixPath := filepath.Join(directory, "prefix")
	prefix, err := os.OpenFile(prefixPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return FileInfo{}, 0, "", err
	}
	hash := sha256.New()
	const chunkBytes = 8 << 20
	offset := int64(0)
	for offset < size {
		end := min(offset+chunkBytes, size) - 1
		response, err := s.HTTP.S3WithHeader(ctx, storage, "GetObject", key, nil, nil,
			map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", offset, end)})
		if err != nil {
			_ = prefix.Close()
			return FileInfo{}, 0, "", fail(http.StatusUnprocessableEntity, "The file does not exist in the S3 storage, or Coolify cannot read it.")
		}
		body := response.Body
		_, _ = hash.Write(body)
		if offset < ScanBytes {
			remaining := ScanBytes - offset
			if int64(len(body)) > remaining {
				body = body[:remaining]
			}
			if _, err := prefix.Write(body); err != nil {
				_ = prefix.Close()
				return FileInfo{}, 0, "", err
			}
		}
		offset += int64(len(response.Body))
		if len(response.Body) == 0 {
			break
		}
	}
	if err := prefix.Close(); err != nil {
		return FileInfo{}, 0, "", err
	}
	if offset != size {
		return FileInfo{}, 0, "", fail(http.StatusUnprocessableEntity, "The file does not exist in the S3 storage, or Coolify cannot read it.")
	}
	file, err := Inspect(w, prefixPath)
	if err != nil {
		return FileInfo{}, 0, "", err
	}
	databaseimport.GiveToPHP(prefixPath)
	return file, size, hex.EncodeToString(hash.Sum(nil)), nil
}

// PresignS3Get signs a GetObject URL of a loaded storage.
func PresignS3Get(storage outbound.Storage, key string, now time.Time, validFor time.Duration) (string, error) {
	link, err := outbound.PresignURL(storage, "GET", key, nil, validFor, now)
	if err != nil {
		return "", fail(http.StatusBadRequest, "The S3 storage endpoint is invalid.")
	}
	return link, nil
}
