package live

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkerPIDFindsOnlyTheWorker(t *testing.T) {
	proc := t.TempDir()
	add := func(pid, program, cmdline string) {
		directory := filepath.Join(proc, pid)
		if err := os.Mkdir(directory, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(program, filepath.Join(directory, "exe")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "cmdline"), []byte(cmdline), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	add("1", "/sbin/tini", "tini\x00--\x00coolify\x00start\x00")
	add("20", "/usr/local/bin/coolify-go-web", "/usr/local/bin/coolify-go-web\x00")
	add("21", "/usr/local/bin/coolify-go-worker", "/usr/local/bin/coolify-go-worker\x00-hand-back\x00")
	if pid, err := workerPID(proc); err == nil {
		t.Errorf("found %d without a worker", pid)
	}
	add("22", "/usr/local/bin/coolify-go-worker", "/usr/local/bin/coolify-go-worker\x00")
	if pid, err := workerPID(proc); err != nil || pid != 22 {
		t.Errorf("found %d (%v), want 22", pid, err)
	}
}
