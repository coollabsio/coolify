package jobcleanup

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"time"
)

type File struct {
	Name     string    `json:"name"`
	Modified time.Time `json:"modified"`
	Locked   bool      `json:"locked"`
}

func cleanupUploads(s *State, r request) error {
	cutoff := r.Now.Unix() - 3600
	s.Uploads = slices.DeleteFunc(s.Uploads, func(f File) bool {
		return fs.ValidPath(f.Name) && strings.HasPrefix(f.Name, "livewire-tmp/") && !f.Modified.IsZero() && f.Modified.Unix() < cutoff
	})
	return nil
}

type Key struct {
	ID   int64  `json:"id"`
	UUID string `json:"uuid"`
	// The fixture resolves references from servers, applications and git sources.
	InUse       bool   `json:"in_use"`
	Rotation    string `json:"rotation"`
	Replacement int64  `json:"new_private_key_id"`
}

var keyFile = regexp.MustCompile(`^ssh_key@([A-Za-z0-9_-]+)$`)

func cleanupKeys(s *State, r request) error {
	used := map[int64]bool{}
	byUUID := map[string]int64{}
	for _, k := range s.Keys {
		byUUID[k.UUID] = k.ID
		if k.InUse {
			used[k.ID] = true
		}
		if k.Rotation == "running" || k.Rotation == "queued" {
			used[k.ID] = true
			used[k.Replacement] = true
		}
	}
	cutoff := r.Now.AddDate(0, 0, -1).Unix()
	s.KeyFiles = slices.DeleteFunc(s.KeyFiles, func(f File) bool {
		m := keyFile.FindStringSubmatch(f.Name)
		if m == nil || f.Locked || f.Modified.IsZero() || f.Modified.Unix() >= cutoff {
			return false
		}
		id, found := byUUID[m[1]]
		return !found || !used[id]
	})
	return nil
}

type Download struct {
	StorageID      int64  `json:"s3_storage_id"`
	MissingStorage bool   `json:"missing_storage"`
	Key            string `json:"key"`
}

func deleteDownload(s *State, r request) error {
	if r.StorageID == nil || r.Key == "" {
		return errFixture
	}
	if !strings.HasPrefix(r.Key, "coolify-file-downloads/") || !fs.ValidPath(r.Key) {
		return nil
	}
	s.Downloads = slices.DeleteFunc(s.Downloads, func(f Download) bool {
		return !f.MissingStorage && f.StorageID == *r.StorageID && f.Key == r.Key
	})
	return nil
}
