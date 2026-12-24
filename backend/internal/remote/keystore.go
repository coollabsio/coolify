package remote

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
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
func (r *Runner) DeleteKey(uuid string) error {
	if err := os.Remove(r.keyPath(uuid)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
