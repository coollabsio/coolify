package services

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apiresources "app/handlers/api/resources"
	"app/handlers/web/resources"
	webservices "app/handlers/web/services"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/runtimestore"
	"app/internal/services"
	"app/internal/webauth"
	"app/internal/webplace"
)

func TestCustomNameKeepsTemplatePrerequisites(t *testing.T) {
	api := serviceAPI(t, "4")
	err := api.InTx(t.Context(), func(u *apiwrite.Unit) error {
		cache := api.Effects.Redis
		api.Effects.Redis = nil // Read templates from disk.
		defer func() { api.Effects.Redis = cache }()
		destination, err := u.Load("standalone_docker", "id=1")
		if err != nil {
			return err
		}
		const source = "services:\n  beszel:\n    image: henrygd/beszel:latest\n"
		_, err = services.CreateFromCompose(u, services.NewService{
			Environment: 1, Server: 1, Destination: destination, Compose: source, Name: "custom-monitor",
			Template: &composestore.Template{Key: "beszel", Compose: source}, Attributes: apiwrite.M(),
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var gzip bool
	if err := api.DB.QueryRow("SELECT a.is_gzip_enabled FROM service_applications a JOIN services s ON s.id=a.service_id WHERE s.name='custom-monitor' AND a.name='beszel'").Scan(&gzip); err != nil {
		t.Fatal(err)
	}
	if gzip {
		t.Fatal("gzip enabled for Beszel")
	}
}

func TestRejectedComposeFormRollsBackService(t *testing.T) {
	api := serviceAPI(t, "4")
	stubSSHFailure(t, api)
	if _, err := api.DB.Exec("UPDATE server_settings SET is_reachable=true,is_usable=true WHERE server_id=1"); err != nil {
		t.Fatal(err)
	}
	err := api.InTx(t.Context(), func(u *apiwrite.Unit) error {
		destination, err := u.Load("standalone_docker", "id=1")
		if err != nil {
			return err
		}
		_, err = services.CreateFromForm(u, services.NewService{Environment: 1, Server: 1, Destination: destination, Compose: originalCompose})
		return err
	})
	var refused webauth.Refusal
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "Docker Compose rejected the file, so Coolify did not save it.\ninvalid service") {
		t.Fatalf("form error: %v", err)
	}
	var count int
	if err := api.DB.QueryRow("SELECT count(*) FROM services WHERE uuid<>'svc'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("extra services: %d, %v", count, err)
	}
}

type dnsJobs []handoff.Job

func (jobs *dnsJobs) Push(_ context.Context, job handoff.Job) error {
	if job.Class == `App\Jobs\ConfigureDnsRecordJob` {
		*jobs = append(*jobs, job)
	}
	return nil
}

func TestWebComposeEditQueuesDNSBeforeSSHFailure(t *testing.T) {
	api := serviceAPI(t, "4")
	var jobs dnsJobs
	api.Queue = &jobs
	if _, err := api.DB.Exec("UPDATE server_settings SET wildcard_domain='https://example.com'"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.DB.Exec("INSERT INTO integration_tokens (id,uuid,team_id,provider,name,token,capabilities) VALUES (1,'token',1,'cloudflare','test',$1,'[\"dns\"]')", api.Crypt.EncryptString("test")); err != nil {
		t.Fatal(err)
	}
	if _, err := api.DB.Exec("INSERT INTO dns_provider_zones (id,uuid,integration_token_id,provider_zone_id,name) VALUES (1,'zone',1,'zone','example.com')"); err != nil {
		t.Fatal(err)
	}
	stubSSHFailure(t, api)
	err := api.InTx(t.Context(), func(u *apiwrite.Unit) error {
		record, err := u.Load("service", "uuid='svc'")
		if err != nil {
			return err
		}
		c := &webauth.Context{Context: t.Context(), Input: map[string]any{
			"name": "original", "connectToDockerNetwork": false,
			"dockerComposeRaw": originalCompose + "    environment:\n      - SERVICE_FQDN_WEB\n",
		}}
		access := &webauth.Access{}
		place := &webplace.Place{Type: "service", Resource: record, Team: 1, Access: access}
		response, err := webservices.Save(&resources.Page{Context: c, Unit: u, Place: place, Type: "service", Record: record, TeamID: 1, Access: access})
		if err == nil && !strings.Contains(string(response.Body), "invalid service") {
			t.Fatalf("expected SSH failure: %s", response.Body)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var fqdn string
	if err := api.DB.QueryRow("SELECT fqdn FROM service_applications WHERE name='web'").Scan(&fqdn); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(fqdn, ".example.com") || len(jobs) != 1 || jobs[0].Args["hostname"] != strings.TrimPrefix(fqdn, "https://") || jobs[0].Args["onlyUnusedHostname"] != true {
		t.Fatalf("saved %q, jobs %v", fqdn, jobs)
	}
}

func stubSSHFailure(t *testing.T, api *apiwrite.Service) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\ncat >/dev/null\necho 'invalid service' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if _, err := api.DB.Exec("INSERT INTO private_keys (id,uuid,name,team_id,private_key) VALUES (1,'key','key',1,$1)", api.Crypt.EncryptString("test")); err != nil {
		t.Fatal(err)
	}
	api.Remote = remote.New(remote.Options{DB: api.DB, Key: api.Crypt, Config: &remote.Config{StorageDir: dir, HostKeyChecking: "off"}})
}

func TestServiceActionRefusals(t *testing.T) {
	api := serviceAPI(t, "4")
	cache, err := runtimestore.Open("sqlite:" + filepath.Join(t.TempDir(), "cache.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	api.Effects.Redis = cache
	api.Queue = &handoff.Queue{Config: handoff.Config{Redis: cache}}
	if _, err := api.DB.Exec("INSERT INTO service_applications (uuid,service_id,name,image,status) VALUES ('app',1,'web','nginx','running:healthy')"); err != nil {
		t.Fatal(err)
	}
	check := func(action, role string, status int, body string) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/services/svc/"+action, nil)
		req.SetPathValue("uuid", "svc")
		w := httptest.NewRecorder()
		handler := map[string]apiwrite.Handler{"start": Start, "stop": Stop}[action]
		api.Handle(handler)(w, req, access.Member(1, 1, role, nil))
		if w.Code != status || strings.TrimSpace(w.Body.String()) != body {
			t.Errorf("%s %s: %d %s", role, action, w.Code, w.Body.String())
		}
	}
	const denied = `{"message":"You are not authorized to perform this action.","error":"Unauthorized"}`
	check("start", "member", 403, denied)
	check("start", "owner", 400, `{"message":"Service is already running."}`)
	if _, err := api.DB.Exec("UPDATE service_applications SET status='exited'"); err != nil {
		t.Fatal(err)
	}
	check("stop", "member", 403, denied)
	check("stop", "owner", 400, `{"message":"Service is already stopped."}`)
	if _, err := api.DB.Exec(`INSERT INTO activity_log (description,properties,created_at) VALUES ('start','{"type_uuid":"svc","status":"in_progress"}',CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	check("start", "owner", 400, `{"message":"There is a deployment in progress."}`)
}

func TestMoveServiceRequiresSecretAccessInTarget(t *testing.T) {
	api := serviceAPI(t, "4")
	if _, err := api.DB.Exec(`INSERT INTO environments (id,uuid,name,project_id) VALUES(2,'stage','stage',1);
 INSERT INTO integration_tokens (id,uuid,team_id,provider,name,token,capabilities,restrict_to_environments) VALUES (1,'token',1,'vault','test','unused','["secrets"]',true);
 INSERT INTO environment_integration_token VALUES(1,1);
 INSERT INTO secret_manager_links(uuid,resourceable_id,resourceable_type,integration_token_id,name,settings) VALUES ('link',1,'App\Models\Service',1,'prod','{}')`); err != nil {
		t.Fatal(err)
	}
	move := func(status int, want string, env int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/services/svc/move", strings.NewReader(`{"environment_uuid":"stage"}`))
		req.SetPathValue("uuid", "svc")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.Handle(apiresources.Move("service"))(w, req, access.Member(1, 1, "owner", nil))
		var stored int
		err := api.DB.QueryRow("SELECT environment_id FROM services WHERE uuid='svc'").Scan(&stored)
		if w.Code != status || !strings.Contains(w.Body.String(), want) || err != nil || stored != env {
			t.Fatalf("move: %d %s, stored environment %d: %v", w.Code, w.Body.String(), stored, err)
		}
	}
	move(422, "unavailable in the target environment: prod", 1)
	if _, err := api.DB.Exec("INSERT INTO environment_integration_token(environment_id,integration_token_id) VALUES(2,1)"); err != nil {
		t.Fatal(err)
	}
	move(200, "Service moved successfully.", 2)
}

func TestServicePartRestartUsesDeployGrant(t *testing.T) {
	api := serviceAPI(t, "4")
	stubSSHFailure(t, api)
	if _, err := api.DB.Exec(`UPDATE users SET name='Member';
 INSERT INTO team_user(team_id,user_id,role,access) VALUES (1,1,'member','[{"scope":"team","levels":["deploy"]}]');
 INSERT INTO service_applications (uuid,service_id,name,image) VALUES('web',1,'web','nginx')`); err != nil {
		t.Fatal(err)
	}
	user, err := webauth.LoadUser(t.Context(), api.DB, "id=$1", 1)
	if err != nil {
		t.Fatal(err)
	}
	c := &webauth.Context{Context: t.Context(), App: &webauth.App{DB: api.DB}, User: user}
	err = api.InTx(t.Context(), func(u *apiwrite.Unit) error {
		record, err := u.Load("service", "uuid='svc'")
		if err != nil {
			return err
		}
		place, err := webplace.Of(c, u, "service", record)
		if err != nil {
			return err
		}
		part, err := u.Load("service_application", "uuid='web'")
		if err != nil {
			return err
		}
		response, err := webservices.RestartPart(resources.Of(c, place), part)
		if err != nil {
			return err
		}
		if !strings.Contains(string(response.Body), "invalid service") {
			t.Fatalf("expected the SSH error after authorization, got %s", response.Body)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
