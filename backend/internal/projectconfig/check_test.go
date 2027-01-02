package projectconfig

import (
	"path/filepath"
	"slices"
	"testing"

	"app/database/migrations"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/schema"
)

func TestComposeDomainChecks(t *testing.T) {
	address := "sqlite:" + filepath.Join(t.TempDir(), "coolify.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO instance_settings (id) VALUES (0)"); err != nil {
		t.Fatal(err)
	}
	u := &apiwrite.Unit{Ctx: apiwrite.WithReads(t.Context(), db)}
	ctx := &Context{Call: &apiwrite.Call{Unit: u}}
	const first = "https://web.example.com"
	for _, last := range []string{"https://api.example.com:8080/path/*", "invalid"} {
		var got, want Problems
		v := checker{Context: ctx, base: "resources.api", errs: &got}
		v.Entry = apiwrite.M(
			"build", apiwrite.M("pack", "dockercompose"),
			"compose", apiwrite.M("domains", apiwrite.M("web", apiwrite.M("domain", first+","+last))),
		)
		if err := v.application(); err != nil {
			t.Fatal(err)
		}
		v.base = "resources.stack"
		v.Entry = apiwrite.M(
			"compose", "services:\n  web:\n    image: nginx:alpine\n",
			"services", apiwrite.M("web", apiwrite.M("domains", []any{first, last})),
		)
		if err := v.service(); err != nil {
			t.Fatal(err)
		}
		if last == "invalid" {
			want = Problems{
				{"resources.api.compose.domains.web.domain", "Invalid URL: invalid"},
				{"resources.stack.services.web.domains", "Invalid URL: invalid"},
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", last, got, want)
		}
	}
}
