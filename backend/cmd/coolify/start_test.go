package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/config"
)

func TestWorkerOfEachNode(t *testing.T) {
	for _, test := range []struct{ horizon, worker, schedule, argv, scheduler string }{
		{"", "", "", "/usr/local/bin/coolify worker", "true"},
		{"true", "", "false", "/usr/local/bin/coolify worker", "false"},
		{"false", "", "true", "/usr/local/bin/coolify worker -schedule", "true"},
		{"false", "", "false", "", ""},
		{"", "false", "true", "/usr/local/bin/coolify worker -schedule", "true"},
		{"false", "true", "true", "/usr/local/bin/coolify worker", "true"},
	} {
		for name, value := range map[string]string{"HORIZON_ENABLED": test.horizon, "WORKER_ENABLED": test.worker, "SCHEDULER_ENABLED": test.schedule} {
			t.Setenv(name, value)
			if value == "" {
				os.Unsetenv(name)
			}
		}
		config.Use() // Another test can have called Load.
		s, runs := worker()
		if runs != (test.argv != "") {
			t.Errorf("%+v runs a worker: %v", test, runs)
		} else if argv := strings.Join(s.argv, " "); runs && (argv != test.argv || s.settings["COOLIFY_GO_SCHEDULER"] != test.scheduler) {
			t.Errorf("%+v gives %q with the schedule %s", test, argv, s.settings["COOLIFY_GO_SCHEDULER"])
		}
	}
}

// The script writes a line for each start, one when it stops with SIGTERM.
func TestSuperviseRestartsAndStops(t *testing.T) {
	root := t.TempDir()
	t.Setenv("COOLIFY_ROOT", root)
	config.Use() // Another test can have called Load.
	log, program := filepath.Join(root, "log"), filepath.Join(root, "service")
	script := `#!/bin/sh
echo "start $OWN $FROM_FILE" >> ` + log + `
[ $(wc -l < ` + log + `) -gt 1 ] || { (sleep 0.5; echo "left over" >> ` + log + `) & exit 1; }
trap 'sleep 0.3; echo stopped >> ` + log + `; exit 0' TERM
while :; do sleep 0.05; done
`
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("FROM_FILE=file\nOWN=file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lines := func() string { raw, _ := os.ReadFile(log); return string(raw) }
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan struct{})
	go func() {
		service{"service", []string{program}, map[string]string{"OWN": "own"}}.supervise(ctx, []string{"PATH=" + os.Getenv("PATH"), "COOLIFY_VERSION=1"})
		close(ended)
	}()
	const running = "start own file\nstart own file\n"
	for deadline := time.Now().Add(10 * time.Second); lines() != running; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the service did not start again: %q", lines())
		}
	}
	time.Sleep(100 * time.Millisecond) // The shell sets its trap.
	stop()
	<-ended
	if got := lines(); got != running+"stopped\n" {
		t.Errorf("the supervisor did not wait for the end of the service: %q", got)
	}
}
