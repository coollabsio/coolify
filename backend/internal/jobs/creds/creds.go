// Package creds runs the live jobs of credentials.
package creds

import (
	"context"
	"encoding/json"
	"log"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/remote"
	"app/internal/storageprobe"
)

const (
	revalidateLimit = 1200 * time.Second
	lastStorageKey  = "revalidate-unusable-s3-storages:last-id"
	storageBatch    = 100
)

func init() {
	live.Register("RevalidateUnusableS3StoragesJob", revalidateStorages, live.Options{Timeout: 1800 * time.Second, Unique: &live.Unique{For: 1800 * time.Second}})
}

// revalidateStorages tests the storages that failed again. It stops after a time budget, and the next run continues
// after the last storage.
func revalidateStorages(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	cache := remote.RedisCache{Values: d.Redis, Prefix: d.CachePrefix}
	deadline := d.Now().Add(revalidateLimit)
	saved, found, err := cache.Get(ctx, lastStorageKey)
	if err != nil {
		return err
	}
	last := int64(-1)
	if found {
		last = apiwrite.Int(saved)
	}
	for {
		ids, err := unusableStorages(ctx, d, last)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if !d.Now().Before(deadline) {
				return nil
			}
			if err := testStorage(ctx, d, id); ctx.Err() != nil {
				return ctx.Err()
			} else if err != nil {
				log.Printf("cannot test storage %d", id)
			}
			if err := cache.Put(ctx, lastStorageKey, strconv.FormatInt(id, 10), 0); err != nil {
				return err
			}
			last = id
		}
		if len(ids) < storageBatch {
			return cache.Forget(ctx, lastStorageKey)
		}
	}
}

func unusableStorages(ctx context.Context, d *live.Deps, after int64) ([]int64, error) {
	rows, err := d.DB.QueryContext(ctx, "SELECT id FROM s3_storages WHERE NOT is_usable AND id > $1 ORDER BY id LIMIT $2", after, storageBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func testStorage(ctx context.Context, d *live.Deps, id int64) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		storage, err := u.Load("s3_storage", "id=$1", id)
		if err != nil || storage == nil {
			return err
		}
		_, err = storageprobe.Test(u, d, notify.AppURL()+"/settings/advanced", storage, false)
		return err
	})
}
