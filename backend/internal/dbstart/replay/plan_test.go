package replay_test

import (
	"app/internal/dbstart/replay"
	"app/internal/golden"
	"testing"
)

func TestDatabaseStart(t *testing.T) {
	cases, err := golden.Load("../../../../tests/Fixtures/golden/databases")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			got := replay.Start(c.Fixture)
			if err := golden.Compare(c.Expected, got); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUnsafeDatabasePathStopsBeforeAnyWrites(t *testing.T) {
	fixture := map[string]any{
		"operation": "database.start",
		"server":    map[string]any{"name": "host"},
		"database":  map[string]any{"uuid": "../outside", "type": "mysql", "image": "mysql:8"},
	}
	got := replay.Start(fixture)
	if got.Error == nil || len(got.Calls) != 0 || len(got.Files) != 0 {
		t.Fatal("unsafe database path must fail before recording commands or files")
	}
}

func TestFailedDatabaseStartDoesNotPublishProxy(t *testing.T) {
	fixture := map[string]any{
		"operation":      "database.start",
		"server":         map[string]any{"name": "host"},
		"database":       map[string]any{"uuid": "db", "type": "mysql", "image": "mysql:8", "is_public": true, "public_port": 3306},
		"server_replies": []any{map[string]any{"match": "docker compose -f", "exit_code": 1}},
	}
	got := replay.Start(fixture)
	if got.Error == nil || len(got.Calls) != 1 || len(got.Files) != 2 {
		t.Fatal("a failed start must stop after the database batch, before the proxy is configured")
	}
}

func TestUnknownCertificatePathStopsBeforeAnyWrites(t *testing.T) {
	fixture := map[string]any{
		"operation":      "database.start",
		"server":         map[string]any{"name": "host"},
		"database":       map[string]any{"uuid": "db", "type": "mysql", "image": "mysql:8", "enable_ssl": true},
		"server_replies": []any{map[string]any{"match": "for path in", "stdout": "1:missing"}},
	}
	got := replay.Start(fixture)
	if got.Error == nil || len(got.Files) != 0 || len(got.Calls) != 1 {
		t.Fatal("unconfirmed certificate path must stop at the confinement check")
	}
}
