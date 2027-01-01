package main

import (
	"bytes"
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
