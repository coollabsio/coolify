package cleanup

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/databaseimport"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/sitearchive"
	"github.com/redis/go-redis/v9"
)

const (
	uploadsKept    = 24 * time.Hour
	chunksKept     = time.Hour
	siteUploads    = "upload/static-archives"
	importUploads  = "upload/imports"
	storageUploads = "upload/s3-imports"
)

var number = regexp.MustCompile(`^\d+$`)

// disk is storage/app. The root handle keeps every deletion inside it, and links are never followed.
type disk struct{ *os.Root }

func openDisk() (disk, error) {
	root, err := os.OpenRoot(filepath.Join(remote.ConfigFromEnv().StorageDir, "app"))
	return disk{root}, err
}

// list gives the paths of the entries of a directory. A missing directory has none.
func (d disk) list(directory string, want func(fs.DirEntry) bool) ([]string, error) {
	entries, err := fs.ReadDir(d.FS(), directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var paths []string
	for _, entry := range entries {
		if want(entry) {
			paths = append(paths, path.Join(directory, entry.Name()))
		}
	}
	return paths, err
}

func (d disk) directories(directory string) ([]string, error) {
	return d.list(directory, fs.DirEntry.IsDir)
}

// deleteIfEmpty keeps a directory with content, because Remove refuses it.
func (d disk) deleteIfEmpty(directory string) { _ = d.Remove(directory) }

// modified is the time of the newest file, or of the directory when it has no file.
func (d disk) modified(directory string) (time.Time, error) {
	var newest time.Time
	err := fs.WalkDir(d.FS(), directory, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		return err
	})
	if err != nil || !newest.IsZero() {
		return newest, err
	}
	info, err := d.Stat(directory)
	if err != nil {
		return newest, err
	}
	return info.ModTime(), nil
}

// old lists the directories below a directory that nothing changed since the time.
func (d disk) old(directory string, before time.Time) ([]string, error) {
	list, err := d.directories(directory)
	if err != nil {
		return nil, err
	}
	var old []string
	for _, directory := range list {
		modified, err := d.modified(directory)
		if errors.Is(err, fs.ErrNotExist) {
			continue // Another process used it since then.
		}
		if err != nil {
			return nil, err
		}
		if modified.Unix() < before.Unix() {
			old = append(old, directory)
		}
	}
	return old, nil
}

// Uploads is cleanup:database-import-uploads: it deletes the staged backups and site archives that nobody used for a day.
func Uploads(ctx context.Context, d *live.Deps) error {
	files, err := openDisk()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer files.Close()
	c := uploads{d, files, d.Now().Add(-uploadsKept)}
	for _, step := range []func(context.Context) error{c.staged, c.inStorage, c.browser, c.sites, c.deployments} {
		if err := step(ctx); err != nil {
			return err
		}
	}
	return nil
}

type uploads struct {
	*live.Deps
	files  disk
	before time.Time
}

// unlessImporting holds the lock of an import, which reads the upload and then deletes it.
func (c uploads) unlessImporting(ctx context.Context, database string, run func()) error {
	locks, _ := c.Queue.Redis.(*redis.Client)
	unlock, ok, err := remote.RedisCache{Values: c.Redis, Locks: locks, Prefix: c.CachePrefix}.Lock(ctx, databaseimport.ImportLock(database), time.Minute)
	if err != nil || !ok {
		return err
	}
	defer unlock()
	run()
	return nil
}

func (c uploads) deleteUnlessImporting(ctx context.Context, directory, database string) error {
	return c.unlessImporting(ctx, database, func() {
		if c.files.RemoveAll(directory) != nil {
			log.Printf("cleanup: cannot delete the upload %s", directory)
		}
	})
}

// staged deletes API uploads: upload/imports/{team}/{database}/{upload}.
func (c uploads) staged(ctx context.Context) error {
	teams, err := c.files.directories(importUploads)
	if err != nil {
		return err
	}
	for _, team := range teams {
		databases, err := c.files.directories(team)
		if err != nil {
			return err
		}
		for _, database := range databases {
			old, err := c.files.old(database, c.before)
			if err != nil {
				return err
			}
			for _, upload := range old {
				if err := c.deleteUnlessImporting(ctx, upload, path.Base(database)); err != nil {
					return err
				}
			}
			c.files.deleteIfEmpty(database)
		}
		c.files.deleteIfEmpty(team)
	}
	return nil
}

// inStorage deletes browser uploads to S3. An import saves the marker again, so a day counts from its start.
func (c uploads) inStorage(ctx context.Context) error {
	stale, err := databaseimport.StaleS3Uploads(c.files.Root, c.before)
	if err != nil {
		return err
	}
	for _, upload := range stale {
		if err := c.unlessImporting(ctx, upload.Resource, func() { upload.Discard(ctx, c.Deps, c.files.Root) }); err != nil {
			return err
		}
	}
	return nil
}

// browser deletes browser uploads: upload/{team}/{database}, and upload/{database} of older versions.
func (c uploads) browser(ctx context.Context) error {
	old, err := c.files.old("upload", c.before)
	if err != nil {
		return err
	}
	list, err := c.files.directories("upload")
	if err != nil {
		return err
	}
	for _, directory := range list {
		if slices.Contains([]string{importUploads, storageUploads, siteUploads}, directory) {
			continue
		}
		stale, team := []string{directory}, number.MatchString(path.Base(directory))
		if team {
			if stale, err = c.files.old(directory, c.before); err != nil {
				return err
			}
		} else if !slices.Contains(old, directory) {
			continue
		}
		for _, upload := range stale {
			if err := c.deleteUnlessImporting(ctx, upload, path.Base(upload)); err != nil {
				return err
			}
		}
		if team {
			c.files.deleteIfEmpty(directory)
		}
	}
	return nil
}

func (c uploads) archives() sitearchive.Disk {
	return sitearchive.Disk{DB: c.DB, Key: c.Key, HTTP: c.HTTP}
}

// sites deletes site archives that no deployment took: upload/static-archives/{team}/{upload}.
func (c uploads) sites(ctx context.Context) error {
	teams, err := c.files.directories(siteUploads)
	if err != nil {
		return err
	}
	for _, team := range teams {
		old, err := c.files.old(team, c.before)
		if err != nil {
			return err
		}
		id, _ := strconv.ParseInt(path.Base(team), 10, 64)
		for _, upload := range old {
			if err := c.archives().DeleteStaged(ctx, id, filepath.Join(c.files.Name(), upload)); err != nil {
				log.Printf("cleanup: cannot delete the upload %s", upload)
			}
		}
		c.files.deleteIfEmpty(team)
	}
	return nil
}

// deployments deletes the archives of deployments that were cancelled or never ran:
// applications/{uuid}/static-archives/{deployment}, or {deployment}.json for an archive in S3.
func (c uploads) deployments(ctx context.Context) error {
	applications, err := c.files.directories("applications")
	if err != nil {
		return err
	}
	for _, directory := range applications {
		archives, err := c.files.list(directory+"/static-archives", func(entry fs.DirEntry) bool {
			info, err := entry.Info()
			return err == nil && info.Mode().IsRegular() && info.ModTime().Unix() < c.before.Unix()
		})
		if err != nil {
			return err
		}
		for _, archive := range archives {
			if err := c.deployment(ctx, path.Base(directory), archive); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c uploads) deployment(ctx context.Context, application, archive string) error {
	deployment := cmp.Or(strings.TrimSuffix(path.Base(archive), ".json"), path.Base(archive))
	waiting, err := ids(ctx, c.Deps, `SELECT id FROM application_deployment_queues WHERE deployment_uuid = $1 AND status IN ('queued', 'in_progress') LIMIT 1`, deployment)
	if err != nil || len(waiting) > 0 {
		return err
	}
	team, err := ids(ctx, c.Deps, `SELECT p.team_id FROM applications a JOIN environments e ON e.id = a.environment_id JOIN projects p ON p.id = e.project_id
 WHERE a.uuid = $1 AND a.deleted_at IS NULL`, application)
	if err != nil {
		return err
	}
	if len(team) > 0 {
		return c.archives().DeleteDeployment(ctx, team[0], application, deployment)
	}
	if err := c.files.Remove(archive); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("cleanup: cannot delete the archive %s", archive)
	}
	return nil
}

// Chunks is uploads:clear: it deletes the parts of uploads that did not finish within an hour.
func Chunks(_ context.Context, d *live.Deps) error {
	files, err := openDisk()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer files.Close()
	var old []string
	before := d.Now().Add(-chunksKept).Unix()
	err = fs.WalkDir(files.FS(), "chunks", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || !strings.HasSuffix(file, ".part") {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Unix() < before {
			old = append(old, file)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, file := range old {
		if err := files.Remove(file); err != nil {
			log.Printf("cleanup: cannot delete the upload chunk %s", file)
			continue
		}
		for directory := path.Dir(file); directory != "chunks" && files.Remove(directory) == nil; {
			directory = path.Dir(directory)
		}
	}
	return nil
}
