package webhooks

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/handoff"
	"app/internal/schema"
	"app/internal/sqltext"
	"app/models"
	"go.laravel.com/crypt"
)

type configJobs []handoff.Job

func (jobs *configJobs) Push(_ context.Context, job handoff.Job) error {
	*jobs = append(*jobs, job)
	return nil
}

func TestConfigPushCommit(t *testing.T) {
	t.Setenv("COOLIFY_VERSION", "4.7.13")
	address := "sqlite:" + filepath.Join(t.TempDir(), "coolify.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	if err := schema.CreateSQLite(ctx, address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []sqltext.SQL{
		"INSERT INTO teams (id,name) VALUES (1,'team')",
		"INSERT INTO projects (id,uuid,name,team_id) VALUES (1,'project','project',1)",
		"INSERT INTO environments (id,uuid,name,project_id) VALUES (1,'env','production',1)",
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO environment_config_links (uuid,environment_id,mode,repository,branch,webhook_secret,source_type,source_id) VALUES ('link',1,'git','acme/api','main',$1,$2,1)`, key.EncryptString("link"), githubApp); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("2", 40)
	for _, tc := range []struct {
		name   string
		source *gitSource
		want   any
	}{
		{"link", nil, sha},
		{"application", nil, nil},
		{"Git App", &gitSource{class: githubApp, id: 1}, sha},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var jobs configJobs
			service := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}, Crypt: key, Queue: &jobs}
			err := service.InTx(ctx, func(u *apiwrite.Unit) error {
				d := delivery{Call: &apiwrite.Call{Unit: u}}
				if err := d.beginConfigPush(tc.source, []any{"acme/api"}, "main", sha, func(secret string) bool { return secret == tc.name }); err != nil {
					return err
				}
				for _, uuid := range []string{"api", "worker"} {
					held, err := d.wait(u, &models.Application{UUID: uuid, EnvironmentID: 1, ConfigKey: &uuid})
					if err != nil {
						return err
					}
					if !held {
						t.Errorf("%s was not held", uuid)
					}
				}
				return d.flush()
			})
			if err != nil {
				t.Fatal(err)
			}
			var saved any
			if err := db.QueryRowContext(ctx, "SELECT pending_commit_sha FROM environment_config_links WHERE environment_id=1").Scan(&saved); err != nil {
				t.Fatal(err)
			}
			if saved != tc.want {
				t.Errorf("saved commit = %v, want %v", saved, tc.want)
			}
			if len(jobs) != 1 || jobs[0].Class != `App\Jobs\PlanEnvironmentConfigJob` {
				t.Fatalf("unexpected jobs: %v", jobs)
			}
			args := jobs[0].Args
			if args["commit"] != tc.want {
				t.Errorf("plan commit = %v, want %v", args["commit"], tc.want)
			}
			if held, _ := args["heldApplicationUuids"].([]any); !slices.Equal(held, []any{"api", "worker"}) {
				t.Errorf("held applications = %v", held)
			}
		})
	}
}
