package main

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func TestRelayGivesEachLineTheSameForm(t *testing.T) {
	var log bytes.Buffer
	before := output
	output = &log
	defer func() { output = before }()
	relay("web", strings.NewReader(`2026_12_22_120000_add_column (4ms)
2026/12/27 14:02:42 web: listening on 127.0.0.1:8082
2026/12/27 14:02:42 backups: started 0 jobs

  INFO  Root user already exists. Skipping creation.

   WARN  PUSHER_APP_SECRET is not set.
  ERROR  Invalid Root User Environment Variables
  → The password is too short.
INFORMATION stays
no newline at the end`))
	const want = `TIME  web       2026_12_22_120000_add_column (4ms)
TIME  web       listening on 127.0.0.1:8082
TIME  web       backups: started 0 jobs
TIME  web       Root user already exists. Skipping creation.
TIME  web       WARN  PUSHER_APP_SECRET is not set.
TIME  web       ERROR  Invalid Root User Environment Variables
TIME  web         → The password is too short.
TIME  web       INFORMATION stays
TIME  web       no newline at the end
`
	got := regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d`).ReplaceAllString(log.String(), "TIME")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestCommandLogs(t *testing.T) {
	if os.Getenv("COOLIFY_TEST_LOGS") == "1" {
		os.Args = []string{"coolify", "test-logs"}
		log.SetFlags(0)
		register("test-logs", "", func(context.Context, []string) error {
			log.Print("worker ready")
			log.Print("failure\n-----BEGIN PRIVATE KEY-----\nsample\n-----END PRIVATE KEY-----\nretry")
			slog.Error("failed", "token", "synthetic")
			return nil
		})
		main()
		return
	}
	t.Setenv("COOLIFY_TEST_LOGS", "1")
	t.Setenv("COOLIFY_CLOUD", "false")
	for _, tc := range []struct{ selfHosted, enabled, key, token string }{
		{"true", "", "<REDACTED>", "<REDACTED>"},
		{"false", "false", "<REDACTED>", "<REDACTED>"},
		{"true", "false", "-----BEGIN PRIVATE KEY-----\nsample\n-----END PRIVATE KEY-----", "synthetic"},
	} {
		t.Setenv("SELF_HOSTED", tc.selfHosted)
		t.Setenv("LOG_REDACTION_ENABLED", tc.enabled)
		var out bytes.Buffer
		cmd := exec.Command(os.Args[0], "-test.run=^TestCommandLogs$")
		cmd.Stderr = &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v: %s", err, out.String())
		}
		want := "worker ready\nfailure\n" + tc.key + "\nretry\nERROR failed token=" + tc.token + "\n"
		if out.String() != want {
			t.Errorf("self-hosted %s, enabled %q: got %q", tc.selfHosted, tc.enabled, out.String())
		}
	}
}
