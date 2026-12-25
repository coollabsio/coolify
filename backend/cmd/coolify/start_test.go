package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestServicesOfEachNode(t *testing.T) {
	for _, test := range []struct{ jobs, schedule, argv, scheduler string }{
		{"", "", "/usr/local/bin/coolify-go-worker", "true"},
		{"true", "false", "/usr/local/bin/coolify-go-worker", "false"},
		{"false", "true", "/usr/local/bin/coolify-go-worker -schedule", "true"},
		{"false", "false", "", ""},
	} {
		if test.jobs != "" {
			t.Setenv("HORIZON_ENABLED", test.jobs)
			t.Setenv("SCHEDULER_ENABLED", test.schedule)
		}
		list := services()
		i := slices.IndexFunc(list, func(s service) bool { return strings.HasSuffix(s.argv[0], "worker") })
		if i < 0 {
			if test.argv != "" {
				t.Errorf("%+v has no worker", test)
			}
		} else if argv := strings.Join(list[i].argv, " "); argv != test.argv || list[i].settings["COOLIFY_GO_SCHEDULER"] != test.scheduler {
			t.Errorf("%+v gives %q with the schedule %s", test, argv, list[i].settings["COOLIFY_GO_SCHEDULER"])
		}
		// The dashboard, its API, the live updates and the terminal run on each node.
		if len(list) < 4 {
			t.Errorf("%+v has only %d services", test, len(list))
		}
	}
}

// The script writes a line for each start, one when it stops with SIGTERM.
func TestSuperviseRestartsAndStops(t *testing.T) {
	root := t.TempDir()
	t.Setenv("COOLIFY_ROOT", root)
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
		service{[]string{program}, map[string]string{"OWN": "own"}}.supervise(ctx, []string{"PATH=" + os.Getenv("PATH"), "COOLIFY_VERSION=1"})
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
