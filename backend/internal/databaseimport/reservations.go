package databaseimport

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpserialize"
	"app/internal/remote"
)

const (
	maxTeamBytes  = 2 * maxBytes
	maxTotalBytes = 100 * gibibyte
	minFreeBytes  = 2 * gibibyte
	reserveTime   = 2 * time.Hour

	reservationsKey = "database-import-uploads:reservations"
	tooManyUploads  = "Too many uploads at the same time. Try again later."
	aboveDeclared   = "The upload is larger than its declared size."
)

func releasedKey(upload string) string { return reservationsKey + ":released:" + upload }

func noRoom(message string) error {
	return apiwrite.FailMessage(http.StatusInsufficientStorage, message)
}

// reservations is the cache value of UploadStorage: an array by upload with team, reserved, received, chunks and
// expires_at. PHP counts the same uploads, so the value keeps its format.
type reservations struct {
	cache remote.RedisCache
	*phpserialize.Value
}

func number(v *phpserialize.Value, key string) int64 {
	n, _ := v.Get(key).Integer()
	return n
}

// loadReservations is activeReservations().
func loadReservations(c *apiwrite.Call) (*reservations, error) {
	shared, err := c.Cache()
	if err != nil {
		return nil, err
	}
	cache, ok := shared.(remote.RedisCache)
	if !ok {
		return nil, errors.New("the upload reservations need Redis")
	}
	raw, found, err := cache.Get(c.Ctx, reservationsKey)
	if err != nil {
		return nil, err
	}
	r := &reservations{cache, phpserialize.List()}
	if !found {
		return r, nil
	}
	stored, err := phpserialize.Parse(raw)
	if err != nil {
		return nil, err
	}
	for _, item := range stored.Items() {
		_, released, err := cache.Get(c.Ctx, releasedKey(item.Key.String()))
		if err != nil {
			return nil, err
		}
		if !released && number(item.Value, "expires_at") > c.Now().Unix() {
			r.Set(item.Key.String(), item.Value)
		}
	}
	return r, nil
}

// reserve is UploadStorage::accept(): it counts a chunk against the reservation of its upload. The first chunk reserves
// the declared size.
func reserve(c *apiwrite.Call, upload string, declared, chunk, size int64) error {
	err := c.Block(reservationsKey+":lock", 30*time.Second, 10*time.Second, func() error {
		all, err := loadReservations(c)
		if err != nil {
			return err
		}
		own := all.Get(upload)
		if own == nil {
			if declared > 0 && size > declared {
				return fail(aboveDeclared)
			}
			own = phpserialize.List()
			own.Set("team", phpserialize.Number(c.P.TeamID))
			own.Set("reserved", phpserialize.Number(max(declared, size)))
			own.Set("received", phpserialize.Number(0))
			own.Set("chunks", phpserialize.List())
			if err := all.checkRoom(c.P.TeamID, number(own, "reserved")); err != nil {
				return err
			}
			// A client can send the key of a released upload again.
			if err := all.cache.Forget(c.Ctx, releasedKey(upload)); err != nil {
				return err
			}
		}
		chunks, index := own.Get("chunks"), strconv.FormatInt(chunk, 10)
		received := number(own, "received") - number(chunks, index) + size
		if received > number(own, "reserved") {
			return fail(aboveDeclared)
		}
		if free, _ := disk(); free-size < minFreeBytes {
			return noRoom("Not enough free disk space for uploads.")
		}
		chunks.Set(index, phpserialize.Number(size))
		own.Set("received", phpserialize.Number(received))
		own.Set("expires_at", phpserialize.Number(c.Now().Add(reserveTime).Unix()))
		all.Set(upload, own)
		return all.cache.Values.Set(c.Ctx, all.cache.Prefix+reservationsKey, all.Encode(), reserveTime).Err()
	})
	if errors.Is(err, apiwrite.ErrLockTimeout) {
		return apiwrite.FailMessage(http.StatusTooManyRequests, tooManyUploads)
	}
	return err
}

// release ends the reservation of a finished upload. Its staged file counts with its size on disk now.
func release(c *apiwrite.Call, upload string) error {
	cache, err := c.Cache()
	if err != nil {
		return err
	}
	return cache.Put(c.Ctx, releasedKey(upload), "1", reserveTime)
}

// checkRoom is ensureRoomFor().
func (r *reservations) checkRoom(team, size int64) error {
	var ofTeam, ofAll, unreceived int64
	for _, item := range r.Items() {
		reserved := number(item.Value, "reserved")
		ofAll += reserved
		unreceived += reserved - number(item.Value, "received")
		if number(item.Value, "team") == team {
			ofTeam += reserved
		}
	}
	id := strconv.FormatInt(team, 10)
	if stagedBytes(id)+stagedBytes("imports/"+id)+ofTeam+size > maxTeamBytes {
		return noRoom(fmt.Sprintf("The backup uploads of this team use their storage limit of %d GiB. Import the uploaded backups, or wait until unfinished uploads expire, then try again.", maxTeamBytes/gibibyte))
	}
	if stagedBytes("")+ofAll+size > maxTotalBytes {
		return noRoom("The backup uploads of all teams use their storage limit. Try again later.")
	}
	free, total := disk()
	if max(minFreeBytes, total/10) > free-unreceived-size {
		return noRoom("Not enough free disk space for this upload.")
	}
	return nil
}

func storage(path ...string) string {
	return filepath.Join(append([]string{remote.ConfigFromEnv().StorageDir, "app"}, path...)...)
}

// stagedBytes is the size of the files in a folder of storage/app/upload. An import can delete a file in the meantime.
func stagedBytes(folder string) (size int64) {
	_ = filepath.WalkDir(storage("upload", folder), func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			size += info.Size()
		}
		return nil
	})
	return size
}

// disk does not limit an upload when the disk cannot be measured.
func disk() (free, total int64) {
	var stat syscall.Statfs_t
	if syscall.Statfs(storage(), &stat) != nil {
		return math.MaxInt64, 0
	}
	return int64(stat.Bavail) * stat.Frsize, int64(stat.Blocks) * stat.Frsize
}
