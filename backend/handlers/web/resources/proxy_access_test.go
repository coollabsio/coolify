package resources

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/sqltext"
	"app/internal/webauth"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestAdvancedComposeProxyAccess(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := sqltext.New(pool)
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
 CREATE TEMP TABLE users(id bigint,name text,email text,avatar_path text,avatar_storage_type text,
     avatar_s3_storage_id bigint,updated_at timestamp,force_password_reset boolean,current_team_id bigint,password text,
     remember_token text,two_factor_secret text,two_factor_recovery_codes text,two_factor_confirmed_at timestamp,
     email_verified_at timestamp);
 CREATE TEMP TABLE teams(id bigint,name text,show_boarding boolean,is_two_factor_required boolean,avatar_path text,
     avatar_storage_type text,avatar_s3_storage_id bigint,updated_at timestamp);
 CREATE TEMP TABLE team_user(id bigint,user_id bigint,team_id bigint,role text,access json);
 CREATE TEMP TABLE projects(id bigint,uuid text,name text,team_id bigint);
 CREATE TEMP TABLE environments(id bigint,uuid text,name text,project_id bigint);
 INSERT INTO projects VALUES(1,'project','Project',1);
 INSERT INTO environments VALUES(1,'env','Environment',1);
 CREATE TEMP TABLE applications(id bigint,uuid text,build_pack text,environment_id bigint,
     is_http_basic_auth_enabled boolean,ip_allowlist text,deleted_at timestamp,
     git_repository text DEFAULT 'https://example.org/app.git',git_branch text DEFAULT 'main',redirect text DEFAULT 'both');
 CREATE TEMP TABLE application_settings(id bigint,application_id bigint,is_raw_compose_deployment_enabled boolean,
     updated_at timestamp);
 INSERT INTO users VALUES(1,'Owner','owner@example.org');
 INSERT INTO teams VALUES(1,'Team',false,false);
 INSERT INTO team_user VALUES(1,1,1,'owner');
 INSERT INTO applications VALUES(1,'app','dockercompose',1);
 INSERT INTO application_settings VALUES(1,1,false);
 `); err != nil {
		t.Fatal(err)
	}
	user, err := webauth.LoadUser(t.Context(), db, "id=$1", 1)
	if err != nil {
		t.Fatal(err)
	}
	c := &webauth.Context{Context: t.Context(), App: &webauth.App{DB: db}, User: user}
	c.App.Write = &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}}
	for _, tc := range []struct {
		name  string
		basic bool
		ips   string
	}{
		{"basicAuth", true, ""}, {"allowlist", false, "192.0.2.10"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := db.Exec("UPDATE applications SET is_http_basic_auth_enabled=$1,ip_allowlist=NULLIF($2,'')", tc.basic, tc.ips); err != nil {
				t.Fatal(err)
			}
			c.R = httptest.NewRequest("POST", "/advanced", nil)
			err := c.Write(func(u *apiwrite.Unit) error {
				p, err := OpenUUID(c, u, "application", "app")
				if err != nil {
					return err
				}
				settings, err := p.Settings()
				if err != nil {
					return err
				}
				c.Input = map[string]any{}
				for _, prop := range advancedForm(0, settings) {
					c.Input[prop.Name] = prop.Value
				}
				c.Input["action"] = "instantSave"
				c.Input["isRawComposeDeploymentEnabled"] = true
				response, err := SaveAdvanced(p)
				if err != nil {
					return err
				}
				var body struct {
					Toasts []struct{ Type, Description string }
				}
				if response.Status != 200 || json.Unmarshal(response.Body, &body) != nil || len(body.Toasts) != 1 || body.Toasts[0].Type != "error" || !strings.Contains(body.Toasts[0].Description, "Raw Compose") {
					t.Errorf("unexpected response %d %s", response.Status, response.Body)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			var raw bool
			if err := db.QueryRow("SELECT is_raw_compose_deployment_enabled FROM application_settings WHERE application_id=1").Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if raw {
				t.Error("saved raw deployment")
			}
		})
	}
	for _, tc := range []struct {
		name            string
		stored, enabled bool
		username        string
		refused         bool
	}{
		{"clears the username", true, true, "", true}, {"keeps the username", true, true, "demo", false},
		{"turns it on without credentials", false, true, "", true}, {"turns it on", false, true, "demo", false}, {"turns it off", true, false, "", false}, {"stays off", false, false, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := db.Exec("UPDATE applications SET is_http_basic_auth_enabled=$1,ip_allowlist=NULL", tc.stored); err != nil {
				t.Fatal(err)
			}
			if err := c.Write(func(u *apiwrite.Unit) error {
				p, err := OpenUUID(c, u, "application", "app")
				if err != nil {
					return err
				}
				e := &applicationEditor{Page: p, serviceDomains: php.NewArray(), values: apiwrite.Input{Map: apiwrite.M(
					"isHttpBasicAuthEnabled", tc.enabled, "httpBasicAuthUsername", tc.username, "httpBasicAuthPassword", tc.username)}}
				// The other fields of the form are missing here, so only the messages of the credentials count.
				var invalid *webauth.Invalid
				if !errors.As(e.validate(), &invalid) {
					t.Fatal("the form has no validation errors")
				}
				text := fmt.Sprint(invalid.Errors)
				for _, field := range []string{"Username", "Password"} {
					if got := strings.Contains(text, "The "+field+" field is required for HTTP basic authentication."); got != tc.refused {
						t.Errorf("%s refused: %v, want %v", field, got, tc.refused)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
	done := errors.New("roll back")
	for _, tc := range []struct {
		proxy, username string
		enabled         bool
		refused         bool
	}{
		{"CADDY", "a{$HOME}", true, true}, {"CADDY", "a`\"b", true, true}, {"CADDY", "demo{user}", true, false},
		{"CADDY", "a{$HOME}", false, false}, {"TRAEFIK", "a{$HOME}", true, false},
	} {
		t.Run(fmt.Sprintf("username %s on %s, enabled %v", tc.username, tc.proxy, tc.enabled), func(t *testing.T) {
			if err := c.Write(func(u *apiwrite.Unit) error {
				p, err := OpenUUID(c, u, "application", "app")
				if err != nil {
					return err
				}
				e := &applicationEditor{Page: p, serviceDomains: php.NewArray(), server: &application.Server{Server: &compose.Server{ProxyType: tc.proxy}},
					values: apiwrite.Input{Map: apiwrite.M("isHttpBasicAuthEnabled", tc.enabled, "httpBasicAuthUsername", tc.username, "httpBasicAuthPassword", "test",
						"name", "app", "buildPack", "dockerfile", "staticImage", "nginx:alpine", "baseDirectory", "/", "httpBasicAuthHashAlgorithm", "bcrypt",
						"httpBasicAuthBcryptCost", int64(10), "httpBasicAuthArgon2idMemoryCost", int64(8192), "httpBasicAuthArgon2idTimeCost", int64(1))}}
				if err := e.validate(); err != nil {
					t.Fatalf("the form is not valid: %+v", err.(*webauth.Invalid).Errors)
				}
				// The tables here are too small for a complete save, so an accepted username ends in another error.
				var refusal webauth.Refusal
				if refused := errors.As(e.fill(), &refusal) && strings.Contains(string(refusal), "Caddy proxy cannot read this username"); refused != tc.refused {
					t.Errorf("refused %v, want %v", refused, tc.refused)
				}
				return done
			}); !errors.Is(err, done) {
				t.Fatal(err)
			}
		})
	}
	t.Run("shows the credential fields without a save", func(t *testing.T) {
		if _, err := db.Exec("UPDATE applications SET is_http_basic_auth_enabled=false"); err != nil {
			t.Fatal(err)
		}
		if err := c.Write(func(u *apiwrite.Unit) error {
			p, err := OpenUUID(c, u, "application", "app")
			if err != nil {
				return err
			}
			e := &applicationEditor{Page: p, serviceDomains: php.NewArray(), values: apiwrite.Input{Map: apiwrite.M("isHttpBasicAuthEnabled", true)}}
			if err := e.instantSave(true); err != nil {
				return err
			}
			if !e.flag("isHttpBasicAuthEnabled") {
				t.Error("the form does not show the credential fields")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var enabled bool
		if err := db.QueryRow("SELECT is_http_basic_auth_enabled FROM applications WHERE id=1").Scan(&enabled); err != nil {
			t.Fatal(err)
		}
		if enabled {
			t.Error("saved basic authentication without credentials")
		}
	})
}
