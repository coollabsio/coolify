package sitearchive

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/outbound"
	"app/internal/remote"
)

const (
	prefix        = "coolify-uploads/" // UploadStorageService::PREFIX
	maxStaged     = 3
	readBytes     = 8 << 20
	uploadURLTime = time.Hour
	expired       = "The upload was not found or has expired. Upload the archive again."
)

var uuidPattern = regexp.MustCompile(`(?i)^[\da-f]{8}-[\da-f]{4}-[\da-f]{4}-[\da-f]{4}-[\da-f]{12}$`)

// Store is the local disk of Coolify, which PHP shares, with the staged uploads
// of the teams.
type Store struct {
	u    *apiwrite.Unit
	root string // storage/app
}

func New(u *apiwrite.Unit) *Store {
	return &Store{u, filepath.Join(remote.ConfigFromEnv().StorageDir, "app")}
}

// reference is s3.json of a staged upload, and <deployment>.json of a deployment.
type reference struct {
	Storage int64  `json:"s3_storage_id"`
	Key     string `json:"key"`
}

type inspected struct {
	reference
	Archive
}

// own gives new files of a root process to the owner of the storage directory,
// so that the PHP processes can still move and delete them.
func (s *Store) own(paths ...string) {
	info, err := os.Stat(s.root)
	if err != nil || os.Geteuid() != 0 {
		return
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); ok && owner.Uid != 0 {
		for _, path := range paths {
			_ = os.Lchown(path, int(owner.Uid), int(owner.Gid))
		}
	}
}

// directory creates a directory below storage/app and returns its path.
func (s *Store) directory(parts ...string) (string, error) {
	path := s.root
	for part := range strings.SplitSeq(filepath.Join(parts...), "/") {
		path = filepath.Join(path, part)
		err := os.Mkdir(path, 0o700)
		if err == nil {
			s.own(path)
		} else if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return path, nil
}

func (s *Store) write(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return err
	}
	s.own(path)
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (s *Store) staged(team int64, uploadID string) (string, error) {
	if !uuidPattern.MatchString(uploadID) {
		return "", refuse("The upload ID must be a UUID.")
	}
	return filepath.Join(s.root, "upload/static-archives", strconv.FormatInt(team, 10), strings.ToLower(uploadID)), nil
}

// Temporary is the directory for the files of a request.
func (s *Store) Temporary() (string, error) { return s.directory("chunks") }

// HasStaged is hasStagedUpload().
func (s *Store) HasStaged(team int64, uploadID string) (bool, error) {
	directory, err := s.staged(team, uploadID)
	return err == nil && (exists(directory+"/archive") || exists(directory+"/s3.json")), err
}

// storage finds an upload storage of the instance (root team). It is nil when it is gone.
func (s *Store) storage(id int64) (*outbound.Storage, error) {
	found, err := s.u.Exists("s3_storages WHERE id=$1 AND type='s3' AND team_id=0", id)
	if err != nil || !found {
		return nil, err
	}
	storage, err := outbound.LoadStorage(s.u.Ctx, s.u.Effects.Writer, s.u.Crypt, id)
	return &storage, err
}

// Configured is the storage that the instance admin selected for uploads, 0 without one.
func (s *Store) Configured() (int64, error) {
	list, err := s.u.List("s3_storage", "id", "id=(SELECT upload_s3_storage_id FROM instance_settings WHERE id=0) AND type='s3' AND team_id=0 AND is_usable")
	if err != nil || len(list) == 0 {
		return 0, err
	}
	return list[0].ID(), nil
}

// Stage checks a finished upload and moves it to the staging directory of the
// team. It returns the size of the upload.
func (s *Store) Stage(file string, team int64, uploadID string) (Archive, int64, error) {
	archive, err := InspectFile(file)
	if err != nil {
		_ = os.Remove(file)
		return archive, 0, err
	}
	target, err := s.staged(team, uploadID)
	if err != nil {
		return archive, 0, err
	}
	if _, err := s.directory(strings.TrimPrefix(target, s.root+"/")); err != nil {
		return archive, 0, err
	}
	target += "/archive"
	if err := errors.Join(os.Rename(file, target), os.Chmod(target, 0o644)); err != nil {
		return archive, 0, err
	}
	s.own(target)
	info, err := os.Stat(target)
	if err != nil {
		return archive, 0, err
	}
	return archive, info.Size(), s.deleteOld(team)
}

// deleteOld keeps the newest staged uploads of the team.
func (s *Store) deleteOld(team int64) error {
	directory := filepath.Join(s.root, "upload/static-archives", strconv.FormatInt(team, 10))
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	type upload struct {
		path string
		time int64
	}
	var uploads []upload
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.IsDir() {
			uploads = append(uploads, upload{filepath.Join(directory, entry.Name()), info.ModTime().Unix()})
		}
	}
	slices.SortStableFunc(uploads, func(a, b upload) int { return cmp.Compare(b.time, a.time) })
	for _, old := range uploads[min(maxStaged, len(uploads)):] {
		if err := s.deleteStaged(team, old.path); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) deleteStaged(team int64, directory string) error {
	s.deleteObject(team, directory+"/s3.json")
	return os.RemoveAll(directory)
}

// deleteObject deletes the S3 object of a reference. A storage that cannot be
// reached does not stop the cleanup, because the bucket rule deletes the object later.
func (s *Store) deleteObject(team int64, path string) {
	var object reference
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &object) != nil || !strings.HasPrefix(object.Key, fmt.Sprintf("%sstatic-archives/%d/", prefix, team)) {
		return
	}
	storage, err := s.storage(object.Storage)
	if err == nil && storage != nil {
		_, err = s.u.HTTP.S3(s.u.Ctx, *storage, "DeleteObject", object.Key, nil, nil)
	}
	if err != nil {
		log.Print("Could not delete a static site archive from S3 storage.")
	}
}

// Prepared is the reply of prepareS3Upload().
type Prepared struct {
	UploadID, URL string
	Expires       time.Time
}

// PrepareS3 stages an upload that the client sends straight to the upload storage.
func (s *Store) PrepareS3(team int64) (Prepared, error) {
	id, err := s.Configured()
	if err != nil {
		return Prepared{}, err
	}
	if id == 0 {
		return Prepared{}, &Refused{"upload_id", "This instance has no upload storage. Upload the archive to Coolify instead."}
	}
	storage, err := s.storage(id)
	if err != nil {
		return Prepared{}, err
	}
	bits := make([]byte, 16)
	if _, err := rand.Read(bits); err != nil {
		return Prepared{}, err
	}
	bits[6], bits[8] = bits[6]&0x0f|0x40, bits[8]&0x3f|0x80
	uploadID := fmt.Sprintf("%x-%x-%x-%x-%x", bits[:4], bits[4:6], bits[6:8], bits[8:10], bits[10:])
	key := fmt.Sprintf("%sstatic-archives/%d/%s", prefix, team, uploadID)
	directory, err := s.directory("upload/static-archives", strconv.FormatInt(team, 10), uploadID)
	if err != nil {
		return Prepared{}, err
	}
	if err := s.write(directory+"/s3.json", reference{id, key}); err != nil {
		return Prepared{}, err
	}
	if err := s.deleteOld(team); err != nil {
		return Prepared{}, err
	}
	url, err := outbound.PresignURL(*storage, http.MethodPut, key, nil, uploadURLTime, s.u.Now())
	return Prepared{uploadID, url, s.u.Now().Add(uploadURLTime)}, err
}

// Verify is verifyStagedUpload(): it checks an S3 upload before a site is created from it.
func (s *Store) Verify(team int64, uploadID string) error {
	directory, err := s.staged(team, uploadID)
	if err != nil || exists(directory+"/archive") {
		return err
	}
	_, err = s.inspectStaged(team, directory)
	return err
}

// inspectStaged checks a staged S3 upload once, and keeps the result in its
// reference. It deletes an invalid archive.
func (s *Store) inspectStaged(team int64, directory string) (inspected, error) {
	var upload inspected
	raw, err := os.ReadFile(directory + "/s3.json")
	if err != nil {
		return upload, &Refused{"upload_id", expired}
	}
	if err := json.Unmarshal(raw, &upload); err != nil {
		return upload, err
	}
	if upload.SHA != "" {
		return upload, nil
	}
	storage, err := s.storage(upload.Storage)
	if err != nil {
		return upload, err
	}
	if storage == nil {
		return upload, &Refused{"upload_id", "The S3 storage of the upload was deleted. Upload the archive again."}
	}
	if upload.Archive, err = s.inspectObject(*storage, upload.Key); err != nil {
		if errors.As(err, new(*Refused)) {
			err = errors.Join(err, s.deleteStaged(team, directory))
		}
		return upload, err
	}
	return upload, s.write(directory+"/s3.json", upload)
}

func (s *Store) inspectObject(storage outbound.Storage, key string) (Archive, error) {
	head, err := s.u.HTTP.S3(s.u.Ctx, storage, "HeadObject", key, nil, nil)
	if err != nil {
		if failure, ok := errors.AsType[*outbound.S3Error](err); ok && failure.Status == http.StatusNotFound {
			return Archive{}, refuse("The archive was not found in the S3 storage. Upload it again.")
		}
		return Archive{}, refuse("The archive cannot be read from the S3 storage.")
	}
	size, _ := strconv.ParseInt(head.Header.Get("Content-Length"), 10, 64)
	if err := checkSize(size); err != nil {
		return Archive{}, err
	}
	return inspect(&objectReader{store: s, storage: storage, key: key, etag: head.Header.Get("ETag"), size: size})
}

// objectReader reads an object with ranged requests, so Coolify needs no disk
// space for it. Each request must match the ETag of the first.
type objectReader struct {
	store     *Store
	storage   outbound.Storage
	key, etag string
	size      int64
	offset    int64
	rest      []byte
}

func (r *objectReader) Read(p []byte) (int, error) {
	for len(r.rest) == 0 {
		if r.offset >= r.size {
			return 0, io.EOF
		}
		response, err := r.store.u.HTTP.S3WithHeader(r.store.u.Ctx, r.storage, "GetObject", r.key, nil, nil, map[string]string{
			"Range": fmt.Sprintf("bytes=%d-%d", r.offset, min(r.offset+readBytes, r.size)-1), "If-Match": r.etag, "X-Amz-Checksum-Mode": "ENABLED",
		})
		if err != nil {
			return 0, refuse("The archive cannot be read from the S3 storage, or it changed while it was read.")
		}
		r.offset += readBytes
		r.rest = response.Body
	}
	n := copy(p, r.rest)
	r.rest = r.rest[n:]
	return n, nil
}

// Publish moves a staged upload to the archive of a new deployment and queues
// the deployment, which builds the image from it. Status StatusQueued with
// another UUID is a deployment that was already in the queue.
func (s *Store) Publish(app *apiwrite.Record, team int64, uploadID string) (sha string, result deployqueue.Result, err error) {
	directory, err := s.staged(team, uploadID)
	if err != nil {
		return "", result, err
	}
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return "", result, err
	}
	target, err := s.directory("applications", app.UUID(), "static-archives")
	if err != nil {
		return "", result, err
	}
	target += "/" + id
	if exists(directory + "/archive") {
		if sha, err = fileSHA(directory + "/archive"); err != nil {
			return "", result, err
		}
		if os.Rename(directory+"/archive", target) != nil {
			return "", result, &Refused{"upload_id", "The upload cannot be stored. Upload the archive again."}
		}
	} else {
		upload, err := s.inspectStaged(team, directory)
		if err != nil {
			return "", result, err
		}
		sha = upload.SHA
		if err := s.write(target+".json", upload); err != nil {
			return "", result, err
		}
	}
	if err := os.RemoveAll(directory); err != nil {
		return "", result, err
	}

	// Force records that this deployment builds, and keeps a queued redeploy of
	// the same version (which has no archive) from absorbing it.
	result, err = deployqueue.Queue(s.u, deployqueue.Request{Application: app, UUID: id, Commit: sha, Force: true, API: true})
	if err != nil {
		return "", result, err
	}
	if result.UUID != id {
		_ = os.Remove(target)
		s.deleteObject(team, target+".json")
		_ = os.Remove(target + ".json")
		return sha, result, nil
	}
	if err := app.Set("git_commit_sha", sha); err != nil {
		return "", result, err
	}
	return sha, result, s.u.Save(app)
}

func fileSHA(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return hashSHA(file)
}
