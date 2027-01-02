package bootstrap

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/api"
)

// Sharing token timestamps must never enable project edits.
func TestProjectWritesRequireSeparateOptIn(t *testing.T) {
	a := api.App{Effects: &access.Effects{}}
	h, err := Handler(&a)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	h.ServeHTTP(response, httptest.NewRequest("PATCH", "/api/v1/projects/store", nil))
	if response.Code != 404 && response.Code != 405 {
		t.Fatalf("PATCH route available without opt-in: %d", response.Code)
	}
	t.Setenv("COOLIFY_ROOT", "../..")
	t.Setenv("DATABASE_URL", "postgres://localhost/example")
	t.Setenv("COOLIFY_API_EFFECTS", "false")
	t.Setenv("COOLIFY_PROJECT_WRITES", "true")
	if err := API(nil); err == nil || !strings.Contains(err.Error(), "COOLIFY_API_EFFECTS") {
		t.Fatalf("expected missing effects error, got %v", err)
	}
}

// A typo must not silently switch a compatibility run to private counters.
func TestEffectsRequireSharedState(t *testing.T) {
	t.Setenv("COOLIFY_ROOT", "../..")
	t.Setenv("DATABASE_URL", "postgres://localhost/example")
	t.Setenv("COOLIFY_API_EFFECTS", "true")
	t.Setenv("COOLIFY_CACHE_URL", "")
	if err := API(nil); err == nil || !strings.Contains(err.Error(), "COOLIFY_CACHE_URL") {
		t.Fatalf("expected a missing Redis URL error, got %v", err)
	}
	t.Setenv("COOLIFY_CACHE_URL", "redis://localhost/1")
	t.Setenv("REDIS_PREFIX", "")
	t.Setenv("CACHE_PREFIX", "")
	if err := API(nil); err == nil || !strings.Contains(err.Error(), "PREFIX") {
		t.Fatalf("expected a missing prefix error, got %v", err)
	}
}

func TestEffectsDoNotChangeReadPool(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	reader, err := openDB(url, true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	writer, err := openDB(url, false)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	tx, err := writer.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(t.Context(), "CREATE TEMP TABLE effect_probe (id bigint)"); err != nil {
		t.Fatal(err)
	}
	if _, err = reader.Exec("CREATE TEMP TABLE effect_probe (id bigint)"); err == nil {
		t.Fatal("reader accepted a write")
	}
}

func TestProjectWritesRejectMissingOrInvalidKey(t *testing.T) {
	a := api.App{ProjectWrites: true, Effects: &access.Effects{}}
	for _, key := range []string{"", "base64:invalid"} {
		t.Setenv("APP_KEY", key)
		if _, err := Handler(&a); err == nil || !strings.Contains(err.Error(), "APP_KEY") || (key != "" && strings.Contains(err.Error(), key)) {
			t.Fatal("expected a safe configuration error before accepting project writes")
		}
	}
}
