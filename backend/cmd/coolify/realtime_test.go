package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRealtimeNeedsItsOwnSecretInProduction(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "release.json"), []byte(`{"stable":{"coolify":"4.0.0"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COOLIFY_ROOT", root)
	t.Setenv("DATABASE_URL", "sqlite:"+filepath.Join(root, "realtime.sqlite"))
	for _, test := range []struct {
		environment, secret string
		starts              bool
	}{
		{"production", "", false}, {"production", "coolify", false}, {"", "coolify", false}, {"staging", "", false},
		{"production", "a-random-value", true}, {"local", "coolify", true}, {"testing", "", true},
	} {
		t.Setenv("APP_ENV", test.environment)
		t.Setenv("PUSHER_APP_SECRET", test.secret)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := serveRealtime(ctx, []string{"127.0.0.1:0"})
		if refused := err != nil && strings.Contains(err.Error(), "PUSHER_APP_SECRET"); refused == test.starts || err != nil && !refused {
			t.Errorf("%+v: %v", test, err)
		}
	}
}
