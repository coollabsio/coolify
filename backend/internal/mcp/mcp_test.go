package mcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/schema"
	"app/internal/scopes"
	"app/internal/sqltext"
)

func TestEveryToolHasHandler(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range meta().tools {
		names[tool.name] = true
		if tool.rest == nil && tools[tool.name] == nil {
			t.Errorf("the tool %s of server.json has no handler", tool.name)
		}
	}
	for name := range tools {
		if !names[name] {
			t.Errorf("server.json has no tool %s", name)
		}
	}
	if len(names) != len(meta().tools) || len(names) < 80 {
		t.Errorf("%d names for %d tools", len(names), len(meta().tools))
	}
}

// The replies use JSON_UNESCAPED_SLASHES and JSON_UNESCAPED_UNICODE.
func TestEncodeText(t *testing.T) {
	for want, value := range map[string]any{
		`{"a":"https://x/é \"q\" \\/"}`:  m("a", `https://x/é "q" \/`),
		`{"a":[],"b":{}}`:                m("a", m(), "b", emptyObject),
		"[\"\\u2028\U0001F600\\u0001\"]": []any{"\u2028\U0001F600\x01"},
		`[12,12.5,null]`:                 []any{12.0, 12.5, nil},
	} {
		if got, err := encodeText(value); err != nil || got != want {
			t.Errorf("got %s %v, want %s", got, err, want)
		}
	}
}

func TestBuildQuery(t *testing.T) {
	data, err := apiwrite.Decode([]byte(`{"a b":"x&y","n":null,"t":true,"f":false,"list":[1,"2"],"map":{"k":{"z":1.5}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := buildQuery(data.(fields)), "a+b=x%26y&t=1&f=0&list%5B0%5D=1&list%5B1%5D=2&map%5Bk%5D%5Bz%5D=1.5"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestLogSummary(t *testing.T) {
	entries := `[{"output":"one"},{"output":"secret","hidden":true},{"output":"two","type":"stderr"},{"output":" "},{"output":"three"}]`
	for _, test := range []struct {
		raw, want string
		lines     int
	}{
		{"", `{"available":false,"lines":0,"truncated":false,"text":null}`, 5},
		{entries, `{"available":true,"lines":3,"truncated":false,"text":"one\n[err] two\nthree"}`, 5},
		{entries, `{"available":true,"lines":1,"truncated":true,"text":"three"}`, 1},
		{"plain\r\ntext", `{"available":true,"lines":2,"truncated":false,"text":"plain\ntext"}`, 5},
	} {
		if got, _ := encodeText(logSummary(test.raw, test.lines)); got != test.want {
			t.Errorf("%q: got %s, want %s", test.raw, got, test.want)
		}
	}
}

func TestCheckOrigin(t *testing.T) {
	for origin, allowed := range map[string]bool{
		"": true, "https://coolify.example.com": true, "http://localhost:3000": true, "http://[::1]": true,
		"https://evil.example": false, "null": false, "http://coolify.example.com.evil.example": false,
	} {
		r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		if got := CheckOrigin(w, r, "https://coolify.example.com"); got != allowed || !allowed && w.Code != http.StatusForbidden {
			t.Errorf("%q: allowed %v with status %d", origin, got, w.Code)
		}
	}
}

// testCall is a call of team 1 on a new SQLite database with the given rows.
func testCall(t *testing.T, tool string, rows ...sqltext.SQL) *call {
	t.Helper()
	t.Setenv("COOLIFY_VERSION", "4.7.13")
	address := "sqlite:" + filepath.Join(t.TempDir(), "mcp.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	for _, query := range append([]sqltext.SQL{"INSERT INTO instance_settings (id) VALUES (0)", "INSERT INTO teams (id,name) VALUES (1,'team')"}, rows...) {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	c := &call{
		s:   &Server{DB: db, Write: &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}}},
		ctx: t.Context(), r: httptest.NewRequest(http.MethodPost, "/mcp", nil), name: tool,
	}
	c.p = access.Member(1, 1, "owner", nil)
	return c
}

func TestDeployRefusesAPullRequestWithoutPreview(t *testing.T) {
	c := testCall(t, "deploy",
		"INSERT INTO projects (id,uuid,name,team_id) VALUES (1,'project','shop',1)",
		"INSERT INTO environments (id,uuid,name,project_id) VALUES (1,'environment','production',1)",
		"INSERT INTO applications (id,uuid,name,environment_id,git_repository,git_branch,build_pack,ports_exposes,destination_type,destination_id) VALUES (1,'app','shop',1,'a/b','main','dockerfile','80','App\\Models\\StandaloneDocker',0)",
		"INSERT INTO application_previews (uuid,application_id,pull_request_id,pull_request_html_url,deleted_at) VALUES ('old',1,41,'','2026-01-01 00:00:00')",
	)
	c.args = m("uuid", "app", "pull_request_id", 41)
	result, err := deployTool(c)
	if err != nil {
		t.Fatal(err)
	}
	if !result.failed || result.text != "Pull request 41 not found for this resource." {
		t.Errorf("got %q", result.text)
	}
	if queued, err := c.count("SELECT id FROM application_deployment_queues"); err != nil || queued != 0 {
		t.Errorf("%d deployments, %v", queued, err)
	}
}

func TestResourceOfAnUnknownApplicationIsNoInternalError(t *testing.T) {
	c := testCall(t, "")
	c.args = m()
	_, err := readResource(c, message{params: m("uri", "coolify://application/unknown")})
	var refused *rpcError
	if !errors.As(err, &refused) || refused.code != invalidParams || refused.message != "Application [unknown] not found." {
		t.Errorf("got %#v", err)
	}
}

func TestSearchResources(t *testing.T) {
	c := testCall(t, "search_resources", "INSERT INTO projects (id,uuid,name,team_id) VALUES (1,'first','App!12',1),(2,'second','App!_%',1)")
	search := func(query string, limit int) *response {
		t.Helper()
		c.args = m("query", query, "limit", limit)
		result, err := searchResources(c)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if result := search(strings.Repeat("é", 256), 1); !result.failed || result.text != "query must not exceed 255 characters." {
		t.Errorf("long query: %s", result.text)
	}
	if result := search(strings.Repeat("é", 255), 1); result.failed {
		t.Error(result.text)
	}
	for _, query := range []string{"app!_%", "app"} {
		limit := 2
		if query == "app" {
			c.p.Layers = [][]scopes.Location{{{Project: "second"}}}
			limit = 1
		}
		result := search(query, limit)
		var body struct {
			Data struct{ Results []struct{ UUID string } }
		}
		if err := json.Unmarshal([]byte(result.text), &body); err != nil || len(body.Data.Results) != 1 || body.Data.Results[0].UUID != "second" {
			t.Errorf("%s: %s", query, result.text)
		}
	}
}

func TestManageApplicationKeepsHiddenRepositoryCredentials(t *testing.T) {
	c := testCall(t, "manage_application",
		"INSERT INTO projects (id,uuid,name,team_id) VALUES (1,'project','shop',1)",
		"INSERT INTO environments (id,uuid,name,project_id) VALUES (1,'environment','production',1)",
		"INSERT INTO applications (id,uuid,name,environment_id,git_repository,git_branch,build_pack,ports_exposes,destination_type,destination_id) VALUES (1,'app','shop',1,'https://user:test@git.example.com/shop.git','main','dockerfile','80','App\\Models\\StandaloneDocker',0)")
	var tool *restTool
	for _, d := range meta().tools {
		if d.name == c.name {
			tool = d.rest
			break
		}
	}
	for _, tc := range []struct {
		url    string
		keep   bool
		layers [][]scopes.Location
	}{
		{"https://git.example.com/shop.git", false, nil},
		{"https://git.example.com/other.git", true, nil},
		{"https://git.example.com/shop.git", true, [][]scopes.Location{{{Project: "other"}}}},
	} {
		c.p.Layers = tc.layers
		c.args = m("action", "update", "uuid", "app", "data", m("name", "renamed", "git_repository", tc.url))
		c.s.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			repo, present := body["git_repository"]
			if body["name"] != "renamed" || present != tc.keep || present && repo != tc.url {
				t.Errorf("unexpected update fields for %s", tc.url)
			}
			w.Write([]byte(`{"uuid":"app"}`))
		})
		if result, err := tool.run(c); err != nil || result.failed {
			t.Fatalf("update: %v, %v", result, err)
		}
	}
}
