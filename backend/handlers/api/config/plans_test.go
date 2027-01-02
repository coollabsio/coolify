package config

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/projectconfig"
	"app/models"
)

func TestInvalidServerLeavesAutoApplyEnabled(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "link.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE servers(id INTEGER,uuid TEXT,team_id INTEGER,deleted_at TEXT);
 INSERT INTO servers VALUES(2,'mine',7,NULL),(3,'other',8,NULL);
 CREATE TABLE standalone_dockers(id INTEGER,server_id INTEGER,uuid TEXT,deleted_at TEXT);
 CREATE TABLE swarm_dockers(id INTEGER,server_id INTEGER,uuid TEXT,deleted_at TEXT);
 INSERT INTO standalone_dockers VALUES(1,3,'elsewhere',NULL);
 CREATE TABLE environment_config_links(id INTEGER,auto_apply BOOLEAN,read_server_id INTEGER,updated_at TIMESTAMP);
 INSERT INTO environment_config_links VALUES(1,true,3,NULL);`); err != nil {
		t.Fatal(err)
	}
	u, _ := (&apiwrite.Service{DB: db}).Joined(t.Context(), db)
	for query, field := range map[string]string{"missing": "server_uuid", "other": "server_uuid", "mine&destination_uuid=elsewhere": "destination_uuid"} {
		req := httptest.NewRequest("PATCH", "/api/v1/config/links/link?auto_apply=0&server_uuid="+query, nil)
		link := &models.EnvironmentConfigLink{ID: 1, AutoApply: true}
		r := &linkRequest{Call: &apiwrite.Call{Unit: u, P: access.Member(1, 7, "admin", nil), R: req}, link: &projectconfig.Link{EnvironmentConfigLink: link, Team: 7}}
		_, err = updateLink(r)
		res, ok := apiwrite.Failure(err)
		if !ok || res.Status != 422 {
			t.Fatalf("expected validation failure, got %v", err)
		}
		body, err := apiwrite.Encode(res.Body)
		if err != nil || !strings.Contains(string(body), field) {
			t.Fatalf("expected %s error, got %s", field, body)
		}
		if ok, err := u.Exists("environment_config_links WHERE id=1 AND auto_apply AND read_server_id=3"); err != nil || !ok {
			t.Fatalf("link changed: %v", err)
		}
	}
}
