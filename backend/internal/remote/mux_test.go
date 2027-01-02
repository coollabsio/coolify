package remote

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestCommandsReuseACheckedMasterUntilItChanges(t *testing.T) {
	directory := t.TempDir()
	calls := filepath.Join(directory, "calls")
	if err := os.WriteFile(filepath.Join(directory, "ssh"), []byte("#!/bin/sh\necho \"$*\" >> '"+calls+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory+":"+os.Getenv("PATH"))
	defer func(old string) { muxDir = old }(muxDir)
	muxDir = directory + "/"

	synctest.Test(t, func(t *testing.T) {
		r := New(Options{Cache: NewMemoryCache(), Config: &Config{MuxEnabled: true, MuxHealthCheckTimeout: 5, MaxRetries: 1}})
		server := &Server{ID: 1, UUID: "a", User: "root", IP: "10.0.0.1"}
		other := &Server{ID: 2, UUID: "b", User: "root", IP: "10.0.0.2"}
		open := func(s *Server) {
			t.Helper()
			next := muxSocket(s) + ".new"
			if err := os.WriteFile(next, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(next, muxSocket(s)); err != nil {
				t.Fatal(err)
			}
		}
		expect := func(when string, s *Server, want int) {
			t.Helper()
			_ = os.Remove(calls)
			for range 3 {
				if !r.masterReusable(t.Context(), s, privateKey{}) {
					t.Fatalf("%s: the master is not reusable", when)
				}
			}
			log, _ := os.ReadFile(calls)
			if got := strings.Count(string(log), "-O check"); got != want {
				t.Errorf("%s: %d checks for 3 commands, want %d", when, got, want)
			}
		}
		open(server)
		open(other)
		expect("first use", server, 1)
		expect("just checked", server, 0)
		expect("another server", other, 1)
		open(server)
		expect("another process replaced the master", server, 1)
		_ = r.Retry(t.Context(), server, Opts{}, nil, func() error { return errors.New("failed") })
		expect("a command failed", server, 1)
		expect("a command failed on another server", other, 0)
		time.Sleep(checkedFor)
		expect("the check is old", server, 1)
		if err := os.Remove(muxSocket(server)); err != nil {
			t.Fatal(err)
		}
		expect("the socket is gone", server, 3)
	})
}
