package noderestore

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"app/internal/apiwrite"
	"app/internal/databaseimport"
	"app/internal/workload"
	"app/models"
)

// StagedFile is the staged upload of a database that passed the checks.
type StagedFile struct {
	UploadID    string
	Filename    string
	Size        int64
	Compression string
	Format      string
	UploadedAt  string
}

type uploadMeta struct {
	Filename    string `json:"filename"`
	Compression string `json:"compression"`
	Format      string `json:"format"`
	UploadedBy  int64  `json:"uploaded_by"`
	UploadedAt  string `json:"uploaded_at"`
}

// UploadResult is the answer of StageNodeDatabaseUpload::receive().
type UploadResult struct {
	Done       bool
	Percentage int64
	Upload     *StagedFile
}

// UploadDirectory is the staging directory of the database, relative to storage/app.
func UploadDirectory(w *models.NodeWorkload) string {
	return "upload/imports/" + strconv.FormatInt(w.TeamID, 10) + "/" + w.UUID
}

// StagedDirectory validates the upload ID and returns its directory relative to storage/app.
func StagedDirectory(w *models.NodeWorkload, uploadID string) (string, error) {
	if !validUUID(uploadID) {
		return "", fail(http.StatusUnprocessableEntity, "The upload ID is invalid.")
	}
	return UploadDirectory(w) + "/" + uploadID, nil
}

// StagedUpload finds the staged upload that passed the checks, or nil.
func StagedUpload(w *models.NodeWorkload, uploadID *string) (*StagedFile, error) {
	base := databaseimport.StoragePath(UploadDirectory(w))
	entries, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		if uploadID != nil && id != *uploadID {
			continue
		}
		if !validUUID(id) {
			continue
		}
		restorePath := filepath.Join(base, id, "restore")
		info, err := os.Stat(restorePath)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(base, id, "upload.json"))
		if err != nil {
			continue
		}
		var meta map[string]any
		if json.Unmarshal(raw, &meta) != nil || meta == nil {
			continue
		}
		text := func(key, fallback string) string {
			if value, ok := meta[key].(string); ok {
				return value
			}
			return fallback
		}
		return &StagedFile{
			UploadID: id, Filename: text("filename", "restore"), Size: info.Size(),
			Compression: text("compression", "none"), Format: text("format", ""), UploadedAt: text("uploaded_at", ""),
		}, nil
	}
	return nil, nil
}

// DiscardUploads deletes the staged uploads of the database, except keep. One database has at most one staged upload.
func DiscardUploads(w *models.NodeWorkload, keep string) error {
	base := databaseimport.StoragePath(UploadDirectory(w))
	entries, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != keep {
			if err := os.RemoveAll(filepath.Join(base, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// SaveUpload moves a checked file into the staging directory and writes upload.json.
func SaveUpload(w *models.NodeWorkload, uploadID, sourcePath, filename string, requestedBy int64, now time.Time) (*StagedFile, error) {
	if _, err := StagedDirectory(w, uploadID); err != nil {
		return nil, err
	}
	if err := DiscardUploads(w, ""); err != nil {
		return nil, err
	}
	directory, err := databaseimport.MakeFolder("upload/imports", strconv.FormatInt(w.TeamID, 10), w.UUID, uploadID)
	if err != nil {
		return nil, err
	}
	target := filepath.Join(directory, "restore")
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(directory)
		}
	}()
	if err := databaseimport.Move(sourcePath, target); err != nil {
		return nil, fail(http.StatusInternalServerError, "The file could not be staged.")
	}
	if err := os.Chmod(target, 0o640); err != nil {
		return nil, fail(http.StatusInternalServerError, "The file could not be staged.")
	}
	file, err := Inspect(w, target)
	if err != nil {
		return nil, err
	}
	name := []rune(baseName(filename))
	if len(name) > 255 {
		name = name[:255]
	}
	meta := uploadMeta{Filename: string(name), Compression: file.Compression, Format: file.Format, UploadedBy: requestedBy, UploadedAt: phptimeISO(now)}
	raw, err := json.Marshal(meta)
	if err != nil {
		return nil, fail(http.StatusInternalServerError, "The file could not be staged.")
	}
	metaPath := filepath.Join(directory, "upload.json")
	if err := os.WriteFile(metaPath, raw, 0o644); err != nil {
		return nil, fail(http.StatusInternalServerError, "The file could not be staged.")
	}
	databaseimport.GiveToPHP(metaPath)
	cleanup = false
	return StagedUpload(w, &uploadID)
}

func baseName(name string) string {
	if at := strings.LastIndexAny(name, `/\`); at >= 0 {
		name = name[at+1:]
	}
	return name
}

func refusedExtension(name string) bool {
	lower := strings.ToLower(name)
	for _, extension := range []string{"zip", "tar", "tar.gz", "tgz", "bz2", "xz"} {
		if strings.HasSuffix(lower, "."+extension) {
			return true
		}
	}
	return false
}

var (
	rdbExtension = regexp.MustCompile(`(?i)^[^./][^/]*\.rdb(\.gz)?$`)
	zstExtension = regexp.MustCompile(`(?i)\.zst$`)
)

func allowedExtension(name string) bool {
	if refusedExtension(name) {
		return false
	}
	inner := zstExtension.ReplaceAllString(name, "")
	return databaseimport.HasAllowedExtension(inner) || rdbExtension.MatchString(inner)
}

const allowedExtensionsMessage = "Unsupported file type. Allowed extensions: sql, sql.gz, gz, dump, bak, bson, bson.gz, archive, archive.gz, dmp, db, db.gz, sqlite, sqlite.gz, sqlite3, sqlite3.gz, rdb, rdb.gz, and each of them with .zst."

// ReceiveUpload is StageNodeDatabaseUpload::receive(). The caller found the database and checked update access.
func ReceiveUpload(c *apiwrite.Call, w *models.NodeWorkload, uploadID string, requestedBy int64, in apiwrite.Input, files map[string]apiwrite.File) (UploadResult, error) {
	if !Supports(w) {
		return UploadResult{}, fail(http.StatusUnprocessableEntity, "Imports are not available for this database type.")
	}
	supported, err := NodeSupports(c.Ctx, w, Capability)
	if err != nil {
		return UploadResult{}, err
	}
	if !supported {
		return UploadResult{}, fail(http.StatusConflict, "The server of this database does not support imports. Upgrade Sentinel and try again.")
	}
	cache, err := c.Cache()
	if err != nil {
		return UploadResult{}, err
	}
	if running, err := ImportActive(c.Ctx, cache, w.ID); err != nil {
		return UploadResult{}, err
	} else if running {
		return UploadResult{}, fail(http.StatusConflict, "An import of this database is running. Wait until it ends.")
	}
	if !validUUID(uploadID) {
		return UploadResult{}, fail(http.StatusUnprocessableEntity, "The upload ID is invalid.")
	}
	file, ok := files["file"]
	if !ok {
		return UploadResult{}, fail(http.StatusUnprocessableEntity, "The file field is required.")
	}
	name := baseName(file.Name)
	if name != "" && refusedExtension(name) {
		return UploadResult{}, fail(http.StatusUnprocessableEntity, RefusedFormatMessage)
	}
	if name == "" || !allowedExtension(name) {
		return UploadResult{}, fail(http.StatusUnprocessableEntity, allowedExtensionsMessage)
	}
	chunked := in.Has("dzchunkindex")
	declared, offset := file.Size, int64(0)
	if chunked {
		declared = apiwrite.Int(in.Get("dztotalfilesize"))
		if in.Get("dztotalfilesize") == nil {
			declared = apiwrite.Int(in.Get("dzTotalFilesize"))
		}
		offset = apiwrite.Int(in.Get("dzchunkbyteoffset"))
	}
	if declared <= 0 || declared > MaxBytes {
		return UploadResult{}, fail(http.StatusUnprocessableEntity, "The file must have a size from 1 byte to 10 GiB.")
	}
	if offset < 0 || offset+file.Size > declared {
		return UploadResult{}, fail(http.StatusUnprocessableEntity, "The chunk does not fit the declared file size.")
	}
	if offset == 0 {
		if err := DiscardUploads(w, ""); err != nil {
			return UploadResult{}, err
		}
		directory, err := databaseimport.MakeFolder("upload/imports", strconv.FormatInt(w.TeamID, 10), w.UUID)
		if err != nil {
			return UploadResult{}, fail(http.StatusInternalServerError, "The file could not be staged.")
		}
		var stat syscall.Statfs_t
		enough := syscall.Statfs(directory, &stat) == nil && uint64(stat.Bavail)*uint64(stat.Frsize) >= uint64(declared)+UploadReserveBytes
		if !enough {
			return UploadResult{}, fail(http.StatusInsufficientStorage, "The Coolify server does not have enough free disk space for this file. It needs the size of the file and 2 GiB more.")
		}
	}
	path := file.Path
	if chunked {
		total := apiwrite.Int(in.Get("dztotalchunkcount"))
		complete, percentage, err := databaseimport.ReceiveChunk(c, file.Path, name, uploadID, apiwrite.Int(in.Get("dzchunkindex")), total)
		if err != nil {
			return UploadResult{}, fail(http.StatusInternalServerError, "The file could not be staged.")
		}
		if complete == "" {
			return UploadResult{Done: false, Percentage: percentage}, nil
		}
		path = complete
		defer os.Remove(path)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() != declared {
		return UploadResult{}, fail(http.StatusUnprocessableEntity, "The uploaded file is incomplete. Upload it again.")
	}
	upload, err := SaveUpload(w, uploadID, path, name, requestedBy, c.Now())
	if err != nil {
		return UploadResult{}, err
	}
	return UploadResult{Done: true, Upload: upload}, nil
}

// FileInfo is the compression and format of an import file.
type FileInfo struct {
	Compression string
	Format      string
}

// Inspect is ImportNodeDatabase::inspect(). It never runs the file and decompresses at most 64 KiB of gzip.
func Inspect(w *models.NodeWorkload, path string) (FileInfo, error) {
	handle, err := os.Open(path)
	if err != nil {
		return FileInfo{}, fail(http.StatusUnprocessableEntity, "The file cannot be read.")
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(handle, head)
	_ = handle.Close()
	raw := head[:n]
	compression := "none"
	switch {
	case bytes.HasPrefix(raw, []byte{0x1f, 0x8b}):
		compression = "gzip"
	case bytes.HasPrefix(raw, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		compression = "zstd"
	}
	if bytes.HasPrefix(raw, []byte("PK\x03\x04")) || bytes.HasPrefix(raw, []byte("PK\x05\x06")) ||
		bytes.HasPrefix(raw, []byte("BZh")) || bytes.HasPrefix(raw, []byte("\xfd7zXZ\x00")) {
		return FileInfo{}, fail(http.StatusUnprocessableEntity, RefusedFormatMessage)
	}
	var sample []byte
	switch compression {
	case "none":
		file, err := os.Open(path)
		if err != nil {
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "The file cannot be read.")
		}
		sample = make([]byte, 65536)
		n, err = io.ReadFull(file, sample)
		_ = file.Close()
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "The file cannot be read.")
		}
		sample = sample[:n]
	case "gzip":
		file, err := os.Open(path)
		if err != nil {
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "The file cannot be read.")
		}
		gz, err := gzip.NewReader(file)
		if err != nil {
			_ = file.Close()
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "The gzip file is damaged.")
		}
		sample, err = io.ReadAll(io.LimitReader(gz, 65536))
		_ = gz.Close()
		_ = file.Close()
		if err != nil {
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "The gzip file is damaged.")
		}
	}
	if sample != nil && len(sample) >= 262 && string(sample[257:262]) == "ustar" {
		return FileInfo{}, fail(http.StatusUnprocessableEntity, RefusedFormatMessage)
	}
	isText := sample != nil && len(sample) > 0 && !bytes.ContainsRune(sample, 0)
	engine := workload.Engine(w)
	if engine == nil {
		return FileInfo{}, fail(http.StatusUnprocessableEntity, "Imports are not available for this database type.")
	}
	format := ""
	switch engine.Type {
	case "postgresql":
		switch {
		case sample == nil:
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "Coolify cannot check a PostgreSQL file that zstd compresses. Upload it uncompressed or compressed with gzip.")
		case bytes.HasPrefix(sample, []byte("PGDMP")):
			format = "dump"
		case isText:
			format = "sql"
		default:
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "A PostgreSQL import needs an SQL file or an archive of pg_dump --format=custom.")
		}
	case "mysql", "mariadb":
		if sample != nil && !isText {
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "A %s import needs an SQL file.", engine.Label)
		}
		format = "sql"
	case "mongodb":
		if sample != nil && !bytes.HasPrefix(sample, []byte{0x6d, 0xe2, 0x99, 0x81}) {
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "A MongoDB import needs an archive of mongodump --archive. BSON files cannot be imported into a cluster database.")
		}
		format = "dump"
	case "redis", "keydb", "dragonfly":
		if sample != nil && !bytes.HasPrefix(sample, []byte("REDIS")) {
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "A %s import needs an RDB file.", engine.Label)
		}
		format = "dump"
	default:
		return FileInfo{}, fail(http.StatusUnprocessableEntity, "Imports are not available for this database type.")
	}
	if engine.Type == "postgresql" && format == "sql" {
		if unsafe, _ := databaseimport.FileRunsPrograms(path); unsafe {
			return FileInfo{}, fail(http.StatusUnprocessableEntity, "The file contains commands that run programs or change the server configuration. Coolify does not import it.")
		}
	}
	return FileInfo{Compression: compression, Format: format}, nil
}
