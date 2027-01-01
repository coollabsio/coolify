package remote

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"app/internal/phpserialize"
	"github.com/redis/go-redis/v9"
)

func (r *Runner) keyPath(uuid string) string {
	return filepath.Join(r.sshDir("keys"), "ssh_key@"+uuid)
}

// StoreKey is PrivateKey::storeInFileSystem().
func (r *Runner) StoreKey(uuid, content string) error {
	key := privateKey{uuid: uuid, path: r.keyPath(uuid), content: content}
	if err := r.storeKeyFile(key); err != nil {
		return err
	}
	r.giveToOwner(key.path, key.path+".lock")
	return nil
}

// DeleteKey is PrivateKey::deleteFromStorage(). A missing file is no error.
func (r *Runner) DeleteKey(uuid string) error { return removeKey(r.keyPath(uuid)) }

// DeleteServerKey deletes the key file of a server that an older version of Coolify left, as Server::forceDisableServer().
// The callers have saved their change already, so a file that stays is no failure of theirs.
func (r *Runner) DeleteServerKey(serverUUID string) {
	if err := removeKey(filepath.Join(r.sshDir("keys"), "id.root@"+serverUUID)); err != nil {
		log.Printf("remote: could not delete the old key file of server %s: %v", serverUUID, err)
	}
}

func removeKey(path string) error {
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

var keyFileName = regexp.MustCompile(`^ssh_key@([a-zA-Z0-9_-]+)$`)

// CleanupKeys is App\Jobs\CleanupUnusedSshKeys: it deletes the key files that nothing used for a day. The files are
// local to one node, so the scheduler of each node must call it. It is no queued job.
func (r *Runner) CleanupKeys(ctx context.Context, now time.Time) error {
	keys, rotating, err := r.rotatingKeys(ctx)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(r.sshDir("keys"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var used map[int64]bool
	for _, entry := range entries {
		match := keyFileName.FindStringSubmatch(entry.Name())
		if match == nil || entry.IsDir() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		err := r.withFreeKeyFile(match[1], func(path string) error {
			info, err := os.Stat(path)
			if err != nil || info.ModTime().Unix() >= now.Add(-24*time.Hour).Unix() {
				return nil
			}
			if used == nil {
				if used, err = r.usedKeys(ctx); err != nil {
					return err
				}
			}
			if id, found := keys[match[1]]; found && (rotating[id] || used[id]) {
				return nil
			}
			return r.DeleteKey(match[1])
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// withFreeKeyFile calls run with the lock that the writers of the file share, and skips a file that is locked now. The
// lock file stays.
func (r *Runner) withFreeKeyFile(uuid string, run func(path string) error) error {
	path := r.keyPath(uuid)
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil
	}
	defer lock.Close()
	r.giveToOwner(path + ".lock")
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return nil
	}
	return run(path)
}

// rotatingKeys returns the ID of each key by its uuid, and the keys that a rotation in PHP uses. PHP keeps the state of
// a rotation as an array in the cache.
func (r *Runner) rotatingKeys(ctx context.Context) (map[string]int64, map[int64]bool, error) {
	cache, ok := r.Cache.(RedisCache)
	if !ok {
		return nil, nil, errors.New("the cleanup of SSH keys needs the cache of PHP")
	}
	rows, err := r.DB.QueryContext(ctx, "SELECT id, uuid FROM private_keys")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	keys, rotating := map[string]int64{}, map[int64]bool{}
	for rows.Next() {
		var id int64
		var uuid string
		if err := rows.Scan(&id, &uuid); err != nil {
			return nil, nil, err
		}
		keys[uuid] = id
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for uuid, id := range keys {
		value, err := cache.Values.Get(ctx, cache.Prefix+"private-key-rotation:"+uuid).Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		state, err := phpserialize.Parse(value)
		if err != nil {
			return nil, nil, err
		}
		if status, _ := state.Get("status").Str(); status == "queued" || status == "running" {
			rotating[id] = true
			if next, ok := state.Get("new_private_key_id").Integer(); ok {
				rotating[next] = true
			}
		}
	}
	return keys, rotating, nil
}

// usedKeys are the keys that PrivateKey::isInUse() reports as used.
func (r *Runner) usedKeys(ctx context.Context) (map[int64]bool, error) {
	rows, err := r.DB.QueryContext(ctx, `SELECT private_key_id FROM servers WHERE deleted_at IS NULL AND private_key_id IS NOT NULL
		UNION SELECT private_key_id FROM applications WHERE deleted_at IS NULL AND private_key_id IS NOT NULL
		UNION SELECT private_key_id FROM github_apps WHERE private_key_id IS NOT NULL
		UNION SELECT private_key_id FROM gitlab_apps WHERE private_key_id IS NOT NULL
		UNION SELECT private_key_id FROM gitea_apps WHERE private_key_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	used := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		used[id] = true
	}
	return used, rows.Err()
}
