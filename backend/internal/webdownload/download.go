// Package webdownload has the parts of a download that the file browser and the backups share: the storage for downloads,
// the limit for each user and the headers.
package webdownload

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"app/internal/compose/php"
	"app/internal/phpserialize"
	"app/internal/remote"
	"app/internal/webauth"
)

const (
	LinkTime      = 60 * time.Second // FileBrowserDownloadController::TOKEN_TTL_SECONDS
	downloadSlots = 3                // FileDownloadStorageService::MAX_PENDING_PER_USER
	slotTime      = 7400 * time.Second
	MaxCopy       = 5 * 1024 * 1024 * 1024
)

func Cache(c *webauth.Context) (remote.RedisCache, error) {
	cache, err := c.App.Write.Cache()
	if err != nil {
		return remote.RedisCache{}, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return redis, errors.New("the cache is not Redis")
	}
	return redis, nil
}

// Storage is FileDownloadStorageService::configuredStorage(), or 0.
func Storage(c *webauth.Context) (id int64, err error) {
	err = c.App.DB.QueryRowContext(c, `SELECT coalesce((SELECT s.id FROM s3_storages s JOIN instance_settings i ON i.file_download_s3_storage_id=s.id
 WHERE i.id=0 AND s.team_id=0 AND s.is_usable AND s.type='s3'),0)`).Scan(&id)
	return id, err
}

// Reserve is FileDownloadStorageService::reserveDownload(). The job frees the slot.
func Reserve(c *webauth.Context, cache remote.RedisCache, download string) (bool, error) {
	for slot := 1; slot <= downloadSlots; slot++ {
		release, ok, err := cache.LockAs(c, fmt.Sprintf("file-download-pending:%d:%d", c.User.ID, slot), download, slotTime)
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		allowed, _, err := c.Limit(fmt.Sprintf("file-browser-s3-download:%d", c.User.ID), 10, 3600)
		if err != nil || !allowed {
			return false, errors.Join(err, release())
		}
		return true, nil
	}
	return false, nil
}

func TextOrNil(result *phpserialize.Value, key string) any {
	if text, ok := result.Get(key).Str(); ok {
		return text
	}
	return nil
}

// Attachment is the header of streamDownload().
func Attachment(name string) string {
	fallback := strings.ReplaceAll(php.ASCII(name), "%", "")
	if fallback == "" {
		fallback = name
	}
	header := "attachment; filename=" + fallback
	if !plainName.MatchString(fallback) {
		header = `attachment; filename="` + strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(fallback) + `"`
	}
	if fallback != name {
		header += "; filename*=utf-8''" + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
	}
	return header
}

var plainName = regexp.MustCompile("^(?i)[a-z0-9!#$%&'*.^_`|~-]+$")
