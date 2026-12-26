package createapplication

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/databaseimport"
	"app/internal/sitearchive"
)

const uploadBytesPerHour = 5 << 30

// ArchiveError is the 422 for an archive that StaticSiteArchive does not accept.
func ArchiveError(err error) error {
	if reason, ok := errors.AsType[*sitearchive.Refused](err); ok {
		return apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", reason.Message, "errors", apiwrite.M(reason.Field, []string{reason.Message})))
	}
	return err
}

// ReceiveArchive is StaticSiteArchive::receiveUpload(): it keeps an archive, or one DropZone chunk of it, for the team of
// c.P. The caller checked that the user can upload for the team. The file is in the storage directory.
func ReceiveArchive(c *apiwrite.Call, in apiwrite.Input, file apiwrite.File, sent bool) (*apiwrite.Response, error) {
	store := sitearchive.New(c.Unit)
	if storage, err := store.Configured(); err != nil {
		return nil, err
	} else if storage != 0 {
		return nil, fileError(http.StatusConflict, "Uploads go to the S3 storage of this instance. Reload the page, or use POST /api/v1/applications/archive/uploads/s3.")
	}
	if !in.Has("upload_id") {
		in.Set("upload_id", in.Get("dzuuid"))
	}
	uploadID := in.Text("upload_id")
	errs := in.Validate(nil, apiwrite.F("upload_id", "required|uuid"))
	if !sent && in.Get("file") == nil {
		errs.Add("file", "The file field is required.")
	} else if !sent {
		errs.Add("file", "The file field must be a file.")
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if apiwrite.Int(in.Get("dztotalfilesize")) > sitearchive.MaxCompressedBytes {
		return nil, fileError(http.StatusUnprocessableEntity, "The archive is larger than 1 GiB.")
	}
	if err := countUpload(c, file.Size); err != nil {
		return nil, err
	}

	path := file.Path
	if in.Has("dztotalchunkcount") && in.Has("dzchunkindex") {
		complete, percentage, err := databaseimport.ReceiveChunk(c, file.Path, file.Name[strings.LastIndexAny(file.Name, `/\`)+1:], uploadID, apiwrite.Int(in.Get("dzchunkindex")), apiwrite.Int(in.Get("dztotalchunkcount")))
		if err != nil {
			return nil, err
		}
		if complete == "" {
			return apiwrite.JSON(http.StatusOK, apiwrite.M("upload_id", uploadID, "done", percentage, "status", true))
		}
		path = complete
	}
	archive, size, err := store.Stage(path, c.P.TeamID, uploadID)
	if err != nil {
		return nil, ArchiveError(err)
	}
	return apiwrite.JSON(http.StatusCreated, apiwrite.M("upload_id", apiwrite.Lower(uploadID), "size", size, "sha", archive.SHA))
}

func fileError(status int, message string) error {
	return apiwrite.Fail(status, apiwrite.M("message", message, "errors", apiwrite.M("file", []string{message})))
}

// countUpload counts the bytes that arrive against the hourly budget of the
// team, in the RateLimiter keys of PHP.
func countUpload(c *apiwrite.Call, size int64) error {
	redis, key := c.Effects.Redis, fmt.Sprintf("%sstatic-archive-upload-bytes:%d", c.Effects.Prefix, c.P.TeamID)
	timer := key + ":timer"
	number := func(key string) int64 {
		value, _ := redis.Get(c.Ctx, key).Int64()
		return value
	}
	if number(key)+size > uploadBytesPerHour {
		left := max(0, number(timer)-c.Now().Unix())
		return fileError(http.StatusTooManyRequests, fmt.Sprintf("This team uploaded more than 5 GiB of archives in the last hour. Try again in %d minutes.", (left+59)/60))
	}
	calls := redis.TxPipeline()
	calls.SetNX(c.Ctx, timer, c.Now().Add(time.Hour).Unix(), time.Hour)
	calls.SetNX(c.Ctx, key, 0, time.Hour)
	calls.IncrBy(c.Ctx, key, size)
	_, err := calls.Exec(c.Ctx)
	return err
}

// Refused gives the message of an archive that StaticSiteArchive does not accept.
func Refused(err error) (message string, ok bool) {
	reason, ok := errors.AsType[*sitearchive.Refused](err)
	if !ok {
		return "", false
	}
	return reason.Message, true
}
