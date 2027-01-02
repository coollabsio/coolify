package remote

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/database"
)

func TestAddressProbeKeepsHostKeysSeparate(t *testing.T) {
	dir := t.TempDir()
	db, err := database.Open("sqlite:"+filepath.Join(dir, "probe.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE server_settings(id INTEGER, ssh_host_key TEXT, is_ssh_host_key_check_disabled BOOLEAN, is_ssh_host_key_check_enforced BOOLEAN); INSERT INTO server_settings VALUES(1,'old-key',false,true)"); err != nil {
		t.Fatal(err)
	}
	runner := New(Options{DB: db, Config: &Config{StorageDir: dir, HostKeyChecking: "enforce"}})
	saved := Server{UUID: "test", Settings: Settings{ID: 1}}
	probe := saved
	probe.ProbeAddress("192.0.2.2", 22)
	probe.Settings.HostKey.String = "new-key"
	probe.Settings.HostKey.Valid = true
	for _, tc := range []struct {
		s   *Server
		key string
	}{{&probe, "new-key"}, {&saved, "old-key"}} {
		args, err := runner.hostKeyOptions(t.Context(), tc.s)
		if err != nil {
			t.Fatal(err)
		}
		path, _ := runner.knownHostsFile("test", tc.key)
		if _, err := os.Stat(path); err != nil || !strings.Contains(strings.Join(args, " "), "UserKnownHostsFile="+path+" -o StrictHostKeyChecking=yes") {
			t.Errorf("wrong host key for %s: %v", tc.key, args)
		}
	}
}
