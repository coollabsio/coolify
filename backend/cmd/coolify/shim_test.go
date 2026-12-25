package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPhpShim(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "coolify"), []byte("#!/bin/sh\nprintf '[%s]' \"$@\"\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args string // The words, with commas between them.
		out  string
		code int
	}{
		{"artisan,root:reset-password", "[root:reset-password]", 3},
		{"artisan,db:seed,--class=RootUserSeeder,--force", "[db:seed][--class=RootUserSeeder][--force]", 3},
		{"artisan,config:show,a b", "[config:show][a b]", 3},
		{"artisan,--no-ansi,-n,migrate:status,--pending", "[migrate:status][--pending][--no-ansi][-n]", 3},
		{"/var/www/html/artisan,up", "[up]", 3},
		{"artisan", "[list]", 3},
		{"artisan,--version", "[--version]", 3},
		{"-r,echo 1;", "", 127},
		{"file.php", "", 127},
		{"", "", 127},
	} {
		var args []string
		if test.args != "" {
			args = strings.Split(test.args, ",")
		}
		command := exec.Command("../../../docker/production/php-shim", args...)
		command.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH")}
		out, err := command.Output()
		var failure *exec.ExitError
		if !errors.As(err, &failure) || failure.ExitCode() != test.code || string(out) != test.out {
			t.Errorf("php %q gives %q and %v, want %q and exit code %d", args, out, err, test.out, test.code)
		} else if test.code == 127 && !strings.Contains(string(failure.Stderr), "coolify list") {
			t.Errorf("php %q does not tell what to do: %q", args, failure.Stderr)
		}
	}
}
