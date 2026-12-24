package remote

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeletedKeyLeavesNoFile(t *testing.T) {
	storage := t.TempDir()
	r := New(Options{Config: &Config{StorageDir: storage}})
	path := filepath.Join(storage, "app/ssh/keys/ssh_key@one")
	if err := r.StoreKey("one", "secret\n"); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	info, statErr := os.Stat(path)
	if err != nil || statErr != nil || string(content) != "secret\n" || info.Mode().Perm() != 0o600 {
		t.Fatalf("stored %q, %v, %v", content, err, info)
	}
	for range 2 {
		if err := r.DeleteKey("one"); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("the key file still exists: %v", err)
		}
	}
}
