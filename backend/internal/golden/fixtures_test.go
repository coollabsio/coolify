package golden_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"app/internal/golden"
)

const fixtures = "../../../tests/Fixtures/golden/"

func TestLoadGoldenCases(t *testing.T) {
	for _, area := range []string{"applications", "databases"} {
		dir := fixtures + area
		cases, err := golden.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		expected, err := filepath.Glob(dir + "/expected/*.yaml")
		if err != nil || len(cases) != len(expected) {
			t.Fatalf("%s: %d cases, %d expected", area, len(cases), len(expected))
		}
		if area == "applications" {
			find := func(name string) map[string]any {
				i := slices.IndexFunc(cases, func(c golden.Case) bool { return c.Name == name })
				if i < 0 {
					t.Fatalf("missing %s", name)
				}
				return cases[i].Fixture
			}
			base, variant := find("build-server"), find("build-server-non-root")
			// Editing one variant must not change another run's inputs.
			variant["project"].(map[string]any)["name"] = "renamed"
			if base["project"].(map[string]any)["name"] == "renamed" {
				t.Error("shared project state between cases")
			}
			fake := golden.NewTransport(variant)
			for host, want := range map[string]string{"golden-server": "/home/ubuntu", "golden-build-server": "/root"} {
				got := fake.Call(golden.Call{Via: "batch", Host: host, Script: "echo $HOME"})
				if got.Stdout != want {
					t.Errorf("%s: got %q", host, got.Stdout)
				}
			}
		}
		t.Logf("loaded %d %s cases", len(cases), area)
	}
}

func TestScriptedTransport(t *testing.T) {
	fake := golden.NewTransport(map[string]any{
		"now":              "2026-01-01T00:00:00Z",
		"sleeps_move_time": true,
		"operation":        "application.deploy",
		"server_replies": []any{
			map[string]any{"match": "poll", "stdout": []any{"busy", "done"}, "duration": 2},
			map[string]any{"match": "deploy", "stderr": "failed", "exit_code": 1},
		},
		"http_replies": []any{map[string]any{"match": "POST https://example.invalid", "status": 409, "body": "duplicate"}},
	})
	poll := golden.Call{Via: "batch", Host: "test", Script: "poll"}
	for _, want := range []string{"busy", "done", "done"} {
		if reply := fake.Call(poll); reply.Stdout != want {
			t.Fatalf("expected %q, got %q", want, reply.Stdout)
		}
	}
	fake.Sleep(time.Second)
	if fake.Now.Second() != 7 {
		t.Fatalf("unexpected time: %s", fake.Now)
	}
	req := golden.Request{Method: "POST", URL: "https://example.invalid", Body: "report"}
	if status, body := fake.HTTP(req); status != 409 || body != "duplicate" {
		t.Fatalf("unexpected reply %d", status)
	}
	cmd := "sudo docker exec -i build tee /artifacts/config > /dev/null"
	reply := fake.Stdin("test", cmd, "deploy\n")
	if reply.ExitCode != 1 || reply.Stderr != "failed" {
		t.Fatalf("unexpected reply %+v", reply)
	}
	msg := "failed"
	want := golden.Transcript{
		Operation: "application.deploy",
		Calls:     []golden.Call{poll, poll, poll, {Via: "stdin", Host: "test", Command: cmd, Input: "<file /artifacts/config>"}},
		Files:     map[string]string{"helper:/artifacts/config": "deploy\n"},
		HTTP:      []golden.Request{req},
		Error:     &msg,
	}
	result := func() golden.Transcript { return fake.Transcript(errors.New(msg)) }
	if err := golden.Compare(want, result()); err != nil {
		t.Fatal(err)
	}
	for label, change := range map[string]func(*golden.Transcript){
		"call order": func(v *golden.Transcript) { v.Calls[0], v.Calls[3] = v.Calls[3], v.Calls[0] },
		"duplicate":  func(v *golden.Transcript) { v.Calls = append(v.Calls, poll) },
		"file":       func(v *golden.Transcript) { v.Files["helper:/artifacts/config"] = "deploy" },
		"request":    func(v *golden.Transcript) { v.HTTP[0].Body = "private" },
		"failure":    func(v *golden.Transcript) { v.Error = nil },
	} {
		got := result()
		change(&got)
		if err := golden.Compare(want, got); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("undetected or unsafe mismatch: %s", label)
		}
	}
}

func TestInvalidTranscriptDoesNotPass(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "expected"), 0700); err != nil {
		t.Fatal(err)
	}
	fixture := "operation: database.start\nnow: '2026-01-01T00:00:00Z'\n"
	if err := os.WriteFile(filepath.Join(dir, "test.yaml"), []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := golden.Load(dir); err == nil {
		t.Fatal("missing transcript passed")
	}
	for _, tail := range []string{"unknown: value\nerror: null\n", "error: null\n---\nfoo: bar\n", ""} {
		doc := "operation: database.start\ncalls: []\nfiles: []\nhttp: []\n" + tail
		if err := os.WriteFile(filepath.Join(dir, "expected/test.yaml"), []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := golden.Load(dir); err == nil {
			t.Errorf("invalid transcript accepted: %q", tail)
		}
	}
}
