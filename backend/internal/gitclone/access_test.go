package gitclone

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/gitsource"
	"app/internal/outbound"
	"go.laravel.com/crypt"
)

// Everyone with root on a server can read the token of git there, so that token must not have the other permissions of
// the GitHub App. The GitHub API calls of the same deployment need them.
func TestGitGetsATokenThatOnlyReadsContents(t *testing.T) {
	var requests atomic.Int32
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body, _ := io.ReadAll(r.Body)
		token := "all-permissions"
		if string(body) == `{"permissions":{"contents":"read"}}` {
			token = "read-contents"
		}
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"token":"`+token+`"}`)
	}))
	defer github.Close()
	t.Setenv("APP_ENV", "testing")
	t.Setenv("COOLIFY_OUTBOUND_FIXTURE", github.URL)

	encrypter, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "sources.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE private_keys(id INTEGER, team_id INTEGER, private_key TEXT);
 CREATE TABLE github_apps(id INTEGER, team_id INTEGER, uuid TEXT, name TEXT, api_url TEXT, html_url TEXT, organization TEXT, custom_user TEXT, custom_port INTEGER,
 app_id INTEGER, installation_id INTEGER, private_key_id INTEGER, is_public BOOLEAN, is_system_wide BOOLEAN, deployments TEXT, client_id TEXT, client_secret TEXT);
 INSERT INTO github_apps VALUES (3, 5, 'app', 'App', 'https://api.github.com', 'https://github.com', NULL, 'git', 22, 1, 2, 4, false, false, NULL, NULL, NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO private_keys VALUES (4, 5, $1)", encrypter.EncryptString(string(pemKey))); err != nil {
		t.Fatal(err)
	}

	app := (&apiwrite.Unit{Service: &apiwrite.Service{}}).New("application")
	for field, value := range map[string]any{"git_repository": "org/private", "source_type": GithubApp, "source_id": 3} {
		if err := app.Set(field, value); err != nil {
			t.Fatal(err)
		}
	}
	client := &gitsource.Client{DB: db, HTTP: outbound.New(nil, false), Key: encrypter, Now: time.Now}
	credentials := &Credentials{DB: db, Client: client}
	for range 2 {
		access, err := credentials.Access(t.Context(), app)
		if err != nil {
			t.Fatal(err)
		}
		if address := access.TokenURL(); !strings.HasPrefix(address, "https://x-access-token:read-contents@github.com") {
			t.Errorf("git uses %s", address)
		}
		source, err := credentials.Github(t.Context(), access.Source)
		if err != nil {
			t.Fatal(err)
		}
		if token, err := client.InstallationToken(t.Context(), source, 0); token != "all-permissions" || err != nil {
			t.Errorf("the API calls use %q, %v", token, err)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("%d token requests, want one for each kind of token", got)
	}
}
