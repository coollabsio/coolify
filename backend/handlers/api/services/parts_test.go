package services

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/sqltext"
)

type proxyJobs []string

func (jobs *proxyJobs) Push(_ context.Context, job handoff.Job) error {
	*jobs = append(*jobs, job.Class)
	return nil
}

func TestPartUpdates(t *testing.T) {
	api := serviceAPI(t, "4")
	for _, query := range []sqltext.SQL{
		"INSERT INTO service_applications (uuid,service_id,name,image) VALUES ('app',1,'web','nginx:alpine')",
		"INSERT INTO service_databases (uuid,service_id,name,image,status,is_public,public_port) VALUES ('db',1,'db','postgres','exited',true,5432)",
	} {
		if _, err := api.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	actor, err := access.ForSession(t.Context(), api.DB, 1, 1, "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	patch := func(t *testing.T, handler apiwrite.Handler, body string, status int) {
		t.Helper()
		req := httptest.NewRequest("PATCH", "/api/v1/services/svc", strings.NewReader(body))
		req.SetPathValue("uuid", "svc")
		req.SetPathValue("app_uuid", "app")
		req.SetPathValue("database_uuid", "db")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.Handle(handler)(w, req, actor)
		if w.Code != status {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
	}
	t.Run("redirect", func(t *testing.T) {
		patch(t, UpdateApplication, `{"redirect":"www","url":"https://www.taken.invalid"}`, 409)
		patch(t, UpdateApplication, `{"redirect":"www"}`, 422)
		patch(t, UpdateApplication, `{"url":"https://demo.invalid:8080/path"}`, 200)
		patch(t, UpdateApplication, `{"redirect":"www"}`, 200)
		var fqdn, ports string
		if err := api.DB.QueryRowContext(t.Context(), "SELECT fqdn,domain_port_overrides FROM service_applications WHERE uuid='app'").Scan(&fqdn, &ports); err != nil {
			t.Fatal(err)
		}
		var overrides map[string]int
		if err := json.Unmarshal([]byte(ports), &overrides); err != nil {
			t.Fatal(err)
		}
		if fqdn != "https://demo.invalid/path,https://www.demo.invalid/path" || overrides["https://www.demo.invalid/path"] != 8080 || overrides["https://demo.invalid/path"] != 8080 {
			t.Fatalf("domains %s overrides %s", fqdn, ports)
		}
	})
	t.Run("proxy changes", func(t *testing.T) {
		var jobs proxyJobs
		api.Queue = &jobs
		owner := actor
		actor = access.Principal{TeamID: 1, UserID: 1, Admin: true}
		patch(t, UpdateDatabase, `{"public_port":80}`, 403)
		patch(t, UpdateDatabase, `{"is_public":true,"public_port":5432}`, 200)
		actor = owner
		patch(t, UpdateDatabase, `{"public_port":80}`, 200)
		var port int
		if err := api.DB.QueryRowContext(t.Context(), "SELECT public_port FROM service_databases WHERE uuid='db'").Scan(&port); err != nil || port != 80 {
			t.Fatalf("port %d: %v", port, err)
		}
		if len(jobs) != 0 {
			t.Fatalf("jobs while stopped: %v", jobs)
		}
		if _, err := api.DB.Exec("UPDATE service_databases SET status='running:healthy' WHERE uuid='db'"); err != nil {
			t.Fatal(err)
		}
		patch(t, UpdateDatabase, `{"public_port_timeout":42}`, 200)
		if len(jobs) != 1 || jobs[0] != `App\Actions\Database\StartDatabaseProxy` {
			t.Fatalf("jobs while running: %v", jobs)
		}
		if _, err := api.DB.Exec("UPDATE service_databases SET status='exited',is_public=false WHERE uuid='db'"); err != nil {
			t.Fatal(err)
		}
		patch(t, UpdateDatabase, `{"is_public":true}`, 422)
		if len(jobs) != 1 {
			t.Fatalf("jobs of a refused change: %v", jobs)
		}
		if _, err := api.DB.Exec("UPDATE service_databases SET status='running:healthy' WHERE uuid='db'"); err != nil {
			t.Fatal(err)
		}
		patch(t, UpdateDatabase, `{"is_public":true}`, 200)
		if len(jobs) != 2 || jobs[1] != `App\Actions\Database\StartDatabaseProxy` {
			t.Fatalf("jobs after the change: %v", jobs)
		}
	})
}
