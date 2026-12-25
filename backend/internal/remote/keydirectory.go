package remote

import (
	"io/fs"
	"os"
	"path/filepath"
)

// ResetKeys empties the directories of the key files and of the open SSH connections. The caller stores the keys again.
func (r *Runner) ResetKeys() error {
	for _, name := range []string{"keys", "mux"} {
		directory := r.sshDir(name)
		if err := os.RemoveAll(directory); err != nil {
			return err
		}
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// OwnKeys gives the key files to a user. A program without that right leaves them as they are.
func (r *Runner) OwnKeys(user, group int) {
	for _, name := range []string{"keys", "mux"} {
		_ = filepath.WalkDir(r.sshDir(name), func(path string, _ fs.DirEntry, err error) error {
			if err == nil {
				_ = os.Lchown(path, user, group)
			}
			return nil
		})
	}
}

// FindKey returns the content of the first key file whose name matches a pattern of filepath.Match. ok is false without one.
func (r *Runner) FindKey(pattern string) (name, content string, ok bool, err error) {
	files, err := filepath.Glob(filepath.Join(r.sshDir("keys"), pattern))
	if err != nil || len(files) == 0 {
		return "", "", false, err
	}
	raw, err := os.ReadFile(files[0])
	return filepath.Base(files[0]), string(raw), err == nil, err
}
