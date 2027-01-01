package databaseimport

import (
	"bytes"
	"cmp"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
)

// maxStaged is the number of finished uploads that a database keeps.
const maxStaged = 3

// Upload receives a backup file, or one DropZone chunk of it, and keeps it for an import. The caller found the database and
// checked that the user can upload a backup.
func Upload(c *apiwrite.Call, database *apiwrite.Record) (_ *apiwrite.Response, err error) {
	in, files, done, err := c.Form("")
	if err != nil {
		return nil, err
	}
	defer done()
	uploadID := in.Text("upload_id")
	errs := in.Validate(nil, apiwrite.F("upload_id", "required|uuid"))
	file, sent := files["file"]
	if !sent && in.Get("file") == nil {
		errs.Add("file", "The file field is required.")
	} else if !sent {
		errs.Add("file", "The file field must be a file.")
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	name := file.Name[strings.LastIndexAny(file.Name, `/\`)+1:]
	extension := extensionOf(name)
	if extension == "" {
		return nil, apiwrite.InvalidField("file", "Unsupported backup file extension.")
	}
	declared := apiwrite.Int(in.Get("dztotalfilesize"))
	if declared > maxBytes {
		return nil, apiwrite.InvalidField("file", "The backup exceeds the 10 GiB limit.")
	}
	chunks := int64(1)
	if in.Has("dztotalchunkcount") {
		chunks = apiwrite.Int(in.Get("dztotalchunkcount"))
	}
	if chunks > 1 && declared <= 0 {
		return nil, apiwrite.InvalidField("dztotalfilesize", "The total file size is required for an upload in more than one chunk.")
	}
	chunked, index := in.Has("dztotalchunkcount") && in.Has("dzchunkindex"), int64(0)
	if chunked {
		index = apiwrite.Int(in.Get("dzchunkindex"))
	}
	upload := fmt.Sprintf("%d:api:%s", c.P.TeamID, uploadID)
	if err := reserve(c, upload, declared, index, file.Size); err != nil {
		return nil, err
	}
	path := file.Path
	if chunked {
		complete, percentage, err := ReceiveChunk(c, file.Path, name, uploadID, index, chunks)
		if err != nil {
			return nil, err
		}
		if complete == "" {
			return apiwrite.JSON(http.StatusOK, apiwrite.M("upload_id", uploadID, "done", percentage, "status", true))
		}
		path = complete
		defer os.Remove(path)
	}
	defer func() { err = errors.Join(err, release(c, upload)) }()
	size, sample, err := inspect(path)
	if err != nil {
		return nil, err
	}
	if size > maxBytes || !matches(extension, sample, size) {
		return nil, apiwrite.InvalidField("file", "Uploaded file failed validation.")
	}
	if err := stage(c, path, database.UUID(), uploadID); err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusCreated, apiwrite.M("upload_id", uploadID, "filename", name, "mime_type", mimeType(sample), "size", size))
}

// ReceiveChunk keeps a DropZone chunk where PHP keeps it. index starts at 0. With all chunks, it returns the whole file, else
// the percentage of the chunks.
func ReceiveChunk(c *apiwrite.Call, file, name, uploadID string, index, total int64) (complete string, percentage int64, err error) {
	return receive(file, chunkID(c, name, uploadID), index+1, total)
}

// chunkID is the name of the upload in the chunk folder of PHP.
func chunkID(c *apiwrite.Call, name, uploadID string) string {
	agent := "no-browser"
	if values := c.R.Header.Values("User-Agent"); len(values) > 0 {
		agent = values[0]
	}
	return fmt.Sprintf("dz-%x-%x-%s", md5.Sum([]byte(name)), md5.Sum([]byte(requestIP(c.R)+agent)), uploadID)
}

// requestIP is $request->ip(). PHP trusts each proxy, so this address is no proof of anything.
func requestIP(r *http.Request) string {
	forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	if ip := net.ParseIP(strings.TrimSpace(forwarded[len(forwarded)-1])); ip != nil {
		return ip.String()
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

var chunkFile = regexp.MustCompile(`^(\d+)\.part$`)

// merging stops two requests with the last chunks from merging the same file. Another upload rarely waits for it.
var merging [64]sync.Mutex

// receive keeps a chunk in the folder of its upload. With all chunks, it returns the whole file, else the percentage of
// the chunks. number starts at 1.
func receive(file, id string, number, total int64) (complete string, percentage int64, err error) {
	name := strconv.FormatInt(number, 10) + ".part"
	if number < 0 {
		id, name = fmt.Sprintf("%s.%d", id, number), fmt.Sprintf("%s.%d.part", id, number)
	}
	parts := []string{"chunks", id[:4]}
	for rest := id[4:]; rest != ""; rest = rest[min(32, len(rest)):] {
		parts = append(parts, rest[:min(32, len(rest))])
	}
	lock := &merging[crc32.ChecksumIEEE([]byte(id))%uint32(len(merging))]
	lock.Lock()
	defer lock.Unlock()
	folder, err := makeFolder(parts...)
	if err != nil {
		return "", 0, err
	}
	if err := move(file, filepath.Join(folder, name)); err != nil {
		return "", 0, err
	}
	if total == 0 {
		return "", 0, errors.New("PHP divides by the number of chunks")
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return "", 0, err
	}
	names := []string{}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".part") {
			names = append(names, entry.Name())
		}
	}
	if percentage = floorDivide(int64(len(names))*100, total); percentage < 100 {
		return "", percentage, nil
	}
	order := func(name string) int64 {
		if match := chunkFile.FindStringSubmatch(name); match != nil {
			n, _ := strconv.ParseInt(match[1], 10, 64)
			return n
		}
		return 0
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Compare(order(a), order(b)) })
	complete = folder + ".part"
	target, err := os.Create(complete)
	giveToPHP(complete)
	if err != nil {
		return "", 0, err
	}
	for _, name := range names {
		if err = appendTo(target, filepath.Join(folder, name)); err != nil {
			break
		}
	}
	if err = errors.Join(err, target.Close()); err != nil {
		_ = os.Remove(complete)
		return "", 0, err
	}
	return complete, 100, os.RemoveAll(folder)
}

func floorDivide(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func appendTo(target io.Writer, path string) error {
	source, err := os.Open(path)
	if err != nil {
		return err
	}
	defer source.Close()
	if _, err := io.Copy(target, source); err != nil {
		return err
	}
	return os.Remove(path)
}

// move works between file systems too: the files of a request are in the temporary directory.
func move(file, target string) error {
	if os.Rename(file, target) == nil {
		giveToPHP(target)
		return os.Chmod(target, 0o644)
	}
	copied, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if err := errors.Join(appendTo(copied, file), copied.Close()); err != nil {
		_ = os.Remove(target)
		return err
	}
	giveToPHP(target)
	return nil
}

// makeFolder creates a folder below storage/app.
func makeFolder(parts ...string) (string, error) {
	folder := storage()
	for part := range strings.SplitSeq(filepath.Join(parts...), "/") {
		folder = filepath.Join(folder, part)
		if err := os.Mkdir(folder, 0o700); err == nil {
			giveToPHP(folder)
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return folder, nil
}

// giveToPHP sets the owner of the storage folder on a new file of a root process, so that PHP can read and delete it.
func giveToPHP(path string) {
	info, err := os.Stat(storage())
	if err != nil || os.Geteuid() != 0 {
		return
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); ok && owner.Uid != 0 {
		_ = os.Lchown(path, int(owner.Uid), int(owner.Gid))
	}
}

// stage moves a finished upload to the place where an import finds it, and deletes the oldest other uploads of the database.
func stage(c *apiwrite.Call, file, database, uploadID string) error {
	err := c.Block("database-import-staging:"+database, time.Minute, 10*time.Second, func() error {
		folder, err := makeFolder("upload/imports", strconv.FormatInt(c.P.TeamID, 10), database, uploadID)
		if err != nil {
			return err
		}
		if err := move(file, filepath.Join(folder, "restore")); err != nil {
			return err
		}
		return deleteOldUploads(c, filepath.Dir(folder), uploadID)
	})
	if errors.Is(err, apiwrite.ErrLockTimeout) {
		return apiwrite.FailMessage(http.StatusTooManyRequests, tooManyUploads)
	}
	return err
}

// deleteOldUploads keeps the uploads while an import of the database can read them.
func deleteOldUploads(c *apiwrite.Call, parent, newest string) error {
	cache, err := c.Cache()
	if err != nil {
		return err
	}
	unlock, ok, err := cache.Lock(c.Ctx, importLock(filepath.Base(parent)), time.Minute)
	if err != nil || !ok {
		return err
	}
	defer unlock()
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	type upload struct {
		name string
		time int64
	}
	var uploads []upload
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.IsDir() && entry.Name() != newest {
			uploads = append(uploads, upload{entry.Name(), info.ModTime().Unix()})
		}
	}
	slices.SortStableFunc(uploads, func(a, b upload) int { return cmp.Compare(b.time, a.time) })
	for _, old := range uploads[min(maxStaged-1, len(uploads)):] {
		if err := os.RemoveAll(filepath.Join(parent, old.name)); err != nil {
			return err
		}
	}
	return nil
}

func inspect(path string) (size int64, sample []byte, err error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, nil, err
	}
	sample, err = io.ReadAll(io.LimitReader(file, 4096))
	return info.Size(), sample, err
}

// matches is contentMatchesExtension(). sample is the start of the file.
func matches(extension string, sample []byte, size int64) bool {
	starts := func(prefixes ...string) bool {
		return slices.ContainsFunc(prefixes, func(prefix string) bool { return bytes.HasPrefix(sample, []byte(prefix)) })
	}
	text := len(sample) > 0 && !bytes.Contains(sample, []byte{0}) && utf8.Valid(sample)
	switch extension {
	case "sql":
		return text
	case "zip":
		return starts("PK\x03\x04", "PK\x05\x06", "PK\x07\x08")
	case "tar":
		return len(sample) >= 262 && string(sample[257:262]) == "ustar"
	case "bz2":
		return starts("BZh")
	case "xz":
		return starts("\xfd7zXZ\x00")
	case "dump", "bak", "archive", "dmp":
		return starts("PGDMP") || text
	case "bson":
		if len(sample) < 5 {
			return false
		}
		length := int64(binary.LittleEndian.Uint32(sample))
		return length >= 5 && length <= size
	case "db", "sqlite", "sqlite3":
		return starts("SQLite format 3\x00")
	}
	return starts("\x1f\x8b") // The other extensions end with gz.
}

// mimeType knows the types of the accepted backups. PHP reads the magic database of libmagic, which also tells some kinds
// of text and zip files apart.
func mimeType(sample []byte) string {
	for _, known := range [][2]string{{"\x1f\x8b", "application/gzip"}, {"PK\x03\x04", "application/zip"}, {"PK\x05\x06", "application/zip"}, {"PK\x07\x08", "application/zip"},
		{"BZh", "application/x-bzip2"}, {"\xfd7zXZ\x00", "application/x-xz"}} {
		if bytes.HasPrefix(sample, []byte(known[0])) {
			return known[1]
		}
	}
	switch {
	case bytes.HasPrefix(sample, []byte("SQLite format 3\x00")) && len(sample) >= 100:
		return "application/vnd.sqlite3"
	case matches("tar", sample, 0) && len(sample) >= 512:
		return "application/x-tar"
	case matches("sql", sample, 0) && len(sample) > 1:
		return "text/plain"
	}
	return "application/octet-stream"
}
