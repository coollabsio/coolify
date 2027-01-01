package remote

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"app/internal/cryptreader"
)

type privateKey struct{ uuid, path, content string }

// NoKey tells that the server has no private key of its team, a ModelNotFoundException in PHP.
type NoKey struct{ err *Error }

func (e *NoKey) Error() string { return e.err.Message }

func (e *NoKey) Unwrap() error { return e.err }

func (r *Runner) sshDir(name string) string {
	return filepath.Join(r.config.StorageDir, "app/ssh", name)
}

// loadKey reads the key of the server, which must belong to the team of the server.
func (r *Runner) loadKey(ctx context.Context, s *Server) (privateKey, error) {
	var key privateKey
	var encrypted string
	err := r.DB.QueryRowContext(ctx, `SELECT uuid, private_key FROM private_keys WHERE team_id = $1 AND id = $2`, s.TeamID, s.PrivateKeyID).Scan(&key.uuid, &encrypted)
	if errors.Is(err, sql.ErrNoRows) {
		id := "."
		if s.PrivateKeyID.Valid {
			id = fmt.Sprintf(" %d", s.PrivateKeyID.Int64)
		}
		return key, &NoKey{&Error{Message: `No query results for model [App\Models\PrivateKey]` + id}}
	}
	if err != nil {
		return key, fmt.Errorf("read private key: %w", err)
	}
	if key.content, err = cryptreader.String(r.Key, encrypted); err != nil {
		return key, &Error{Message: "The payload is invalid."}
	}
	key.path = filepath.Join(r.sshDir("keys"), "ssh_key@"+key.uuid)
	return key, nil
}

// syncKeyFile writes the key file when it is missing or differs from the database. The lock file is
// the one that PrivateKey::storeInFileSystem() takes.
func (r *Runner) syncKeyFile(ctx context.Context, key privateKey) error {
	content, err := os.ReadFile(key.path)
	if err != nil || string(content) != key.content {
		if err == nil {
			r.Log.WarnContext(ctx, "SSH key file content does not match database, resyncing", "key_uuid", key.uuid)
		}
		if err := r.storeKeyFile(key); err != nil {
			return err
		}
	}
	if info, err := os.Stat(key.path); err == nil && info.Mode().Perm() != 0o600 {
		if err := os.Chmod(key.path, 0o600); err != nil {
			r.Log.WarnContext(ctx, "Failed to set SSH key file permissions to 0600", "key_uuid", key.uuid)
		}
	}
	r.giveToOwner(key.path, key.path+".lock")
	return nil
}

func (r *Runner) storeKeyFile(key privateKey) error {
	if err := os.MkdirAll(filepath.Dir(key.path), 0o700); err != nil {
		return &Error{Message: "Failed to create SSH keys storage directory"}
	}
	lock, err := os.OpenFile(key.path+".lock", os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return &Error{Message: "Failed to open lock file for SSH key: " + key.path + ".lock"}
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return &Error{Message: "Failed to acquire lock for SSH key: " + key.path}
	}
	// A rename keeps an ssh that starts now from reading half of a key.
	if err := replaceFile(key.path, key.content); err != nil {
		return &Error{Message: "Failed to write SSH key to filesystem. Check disk space and permissions for: " + key.path}
	}
	return nil
}

func replaceFile(path, content string) error {
	temporary := path + "." + randomName()
	if err := os.WriteFile(temporary, []byte(content), 0o600); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func randomName() string {
	name := make([]byte, 4)
	_, _ = rand.Read(name)
	return hex.EncodeToString(name)
}

// giveToOwner gives files that a root process wrote to the owner of storage/app/ssh, so that the
// PHP web process can still read and replace them.
func (r *Runner) giveToOwner(paths ...string) {
	if os.Geteuid() != 0 {
		return
	}
	info, err := os.Stat(r.sshDir(""))
	if err != nil {
		return
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid == 0 {
		return
	}
	for _, path := range paths {
		_ = os.Chown(path, int(owner.Uid), int(owner.Gid))
	}
}
