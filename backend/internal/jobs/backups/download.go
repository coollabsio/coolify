package backups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"time"

	"app/internal/backupstorage"
	"app/internal/containerfiles"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/remote"

	"go.laravel.com/str"
)

// The times of FileDownloadStorageService. S3 checks a link when the download starts, so a download that has started
// finishes after its link expires.
const (
	linkKept      = 15 * time.Minute
	objectKept    = 6 * time.Hour
	uploadURLKept = time.Hour
	downloadSlots = 3 // MAX_PENDING_PER_USER
)

func init() {
	live.Register("PrepareFileDownloadJob", prepareFileDownload, live.Options{Timeout: 3700 * time.Second,
		Failed: func(ctx context.Context, d *live.Deps, raw json.RawMessage, _ error) error {
			var a fileDownload
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			return a.release(ctx, d)
		}})
}

// fileDownload has a path in a container, or a file on the host of the server when Container is nil.
type fileDownload struct {
	ID        string  `json:"downloadId"`
	User      int64   `json:"userId"`
	Server    int64   `json:"serverId"`
	Container *string `json:"container"`
	Path      string  `json:"path"`
	Directory bool    `json:"isDir"`
	Name      string  `json:"downloadName"`
	Storage   int64   `json:"s3StorageId"`
	Helper    bool    `json:"useHelper"`
}

// prepareFileDownload uploads a download from the managed server to the download storage of the instance, and stores a
// link for the page. The file never passes through the Coolify host.
func prepareFileDownload(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var a fileDownload
	if err := json.Unmarshal(raw, &a); err != nil {
		return err
	}
	link, failure := a.upload(ctx, d)
	if ctx.Err() != nil {
		return ctx.Err() // failed() releases the slot.
	}
	result := phpserialize.List()
	result.Set("user_id", phpserialize.Number(a.User))
	if failure != nil {
		// The text of the error can have the endpoint or a presigned URL.
		log.Printf("the S3 download %q failed", a.ID)
		result.Set("status", phpserialize.Text("failed"))
		result.Set("message", phpserialize.Text("Download failed. The file could not be uploaded to the download storage. Try again, or ask your administrator to check the storage settings."))
	} else {
		result.Set("status", phpserialize.Text("ready"))
		result.Set("url", phpserialize.Text(link))
	}
	return errors.Join(d.Cache().PutValue(ctx, "file-browser-s3-download:"+a.ID, result, linkKept), a.release(ctx, d))
}

func (a fileDownload) release(ctx context.Context, d *live.Deps) (err error) {
	for slot := 1; slot <= downloadSlots; slot++ {
		err = errors.Join(err, d.Cache().Release(ctx, fmt.Sprintf("file-download-pending:%d:%d", a.User, slot), a.ID))
	}
	return err
}

func (a fileDownload) upload(ctx context.Context, d *live.Deps) (link string, err error) {
	list, err := backupstorage.Load(ctx, d, "id", "id = $1 AND team_id = 0 AND is_usable AND type = 's3'", a.Storage)
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", errors.New("The file download storage is not available.")
	}
	server, err := remote.LoadServer(ctx, d.DB, a.Server)
	if err != nil {
		return "", err
	}
	key := downloadsPrefix + str.Random(48)
	// Queue the delete first, so a partial upload is removed as well.
	if err := d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\DeleteFileDownloadJob`, Args: handoff.Args{"s3StorageId": a.Storage, "key": key}, Delay: objectKept}); err != nil {
		return "", err
	}
	storage := list[0]
	if storage.Unreadable {
		return "", errors.New("The payload is invalid.")
	}
	if _, _, _, err := d.HTTP.StorageTarget(ctx, storage.Storage); err != nil {
		return "", err
	}
	disposition := contentDisposition(a.Name)
	target, err := outbound.PresignUpload(storage.Storage, key, disposition, uploadURLKept, time.Now())
	if err != nil {
		return "", err
	}
	if a.Container == nil {
		if err := dockerconf.ShellSafePath(a.Path, "download path"); err != nil {
			return "", err
		}
		command := "curl -fsS --retry 2 " + containerfiles.DispositionHeader(disposition) + " -T " + remote.Quote(a.Path) + " " + remote.Quote(target)
		_, err = d.Remote.Run(ctx, server, []string{"sh -c " + remote.Quote(command)}, remote.Opts{Timeout: time.Hour})
	} else {
		files := containerfiles.Filesystem{Remote: d.Remote, Server: server, Container: *a.Container, Helper: a.Helper}
		if a.Helper {
			if files.Image, err = dockerconf.HelperImage(ctx, d.DB, d.Instance.Root); err != nil {
				return "", err
			}
		}
		err = files.UploadTo(ctx, a.Path, a.Directory, target, disposition)
	}
	if err != nil {
		return "", err
	}
	return outbound.PresignURL(storage.Storage, "GET", key, nil, linkKept, time.Now())
}

var notInFileName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// contentDisposition is FileDownloadStorageService::contentDisposition(). It replaces each byte, also of a character.
func contentDisposition(name string) string {
	fallback := make([]byte, len(name))
	for i := range len(name) {
		if fallback[i] = name[i]; name[i] >= 0x80 || notInFileName.MatchString(name[i:i+1]) {
			fallback[i] = '_'
		}
	}
	text := string(fallback)
	if text == "" || text == "0" {
		text = "download"
	}
	return `attachment; filename="` + text + `"; filename*=UTF-8''` + phpvalue.RawURLEncode(name)
}
