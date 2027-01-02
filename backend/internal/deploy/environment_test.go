package deploy

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/live"
	"app/internal/secretmanager"
)

// The results of the PHP functions for the same input.
//
//go:embed testdata/environment.json
var phpEnvironment []byte

func TestEnvironmentTextIsTheSameAsInPHP(t *testing.T) {
	var expected struct {
		Bash, Compose, Shown, Args [][]string
		Files                      [][]json.RawMessage
		Remote                     []string
	}
	if err := json.Unmarshal(phpEnvironment, &expected); err != nil {
		t.Fatal(err)
	}
	same := func(name, input, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s of %q: got %q, want %q", name, input, got, want)
		}
	}
	for _, c := range expected.Bash {
		same("bash value", c[0], bashDoubleQuoted(c[0]), c[1])
	}
	for _, c := range expected.Compose {
		same("compose value", c[0], composeQuoted(c[0], false), c[1])
		same("compose value with variables", c[0], composeQuoted(c[0], true), c[2])
	}
	for _, c := range expected.Shown {
		key, err := base64.StdEncoding.DecodeString(c[0])
		if err != nil {
			t.Fatal(err)
		}
		same("shown key", string(key), shownKey(string(key)), c[1])
	}
	for _, c := range expected.Args {
		same("Dockerfile argument", c[0], dockerfileArg(c[0]), c[1])
	}
	for _, c := range expected.Files {
		var text string
		var want []struct {
			Keyword    string
			Start, End int
		}
		if err := errorOf(json.Unmarshal(c[0], &text), json.Unmarshal(c[1], &want)); err != nil {
			t.Fatal(err)
		}
		got := dockerInstructions(strings.Split(text, "\n"))
		if len(got) != len(want) {
			t.Errorf("instructions of %q: got %v, want %v", text, got, want)
			continue
		}
		for i, one := range got {
			if one != (dockerInstruction{want[i].Keyword, want[i].Start, want[i].End}) {
				t.Errorf("instruction %d of %q: got %v, want %v", i, text, one, want[i])
			}
		}
	}
	got := secretmanager.LogValues("l1\r\nit's $x", "", "plain")
	slices.Sort(got)
	slices.Sort(expected.Remote)
	if !reflect.DeepEqual(got, expected.Remote) {
		t.Errorf("log values of the secrets: got %q, want %q", got, expected.Remote)
	}
}

func errorOf(all ...error) error {
	for _, err := range all {
		if err != nil {
			return err
		}
	}
	return nil
}

func TestBuildSecretsAreMountedInEachRun(t *testing.T) {
	dockerfile := []string{"FROM a \\", "  AS b", "  run  npm ci \\", "  && npm test", "RUN --mount=type=secret,id=x cat x", "FROM c", "COPY . ."}
	want := []string{"FROM a \\", "  AS b", "ARG COOLIFY_BUILD_SECRETS_HASH", "RUN --mount=M npm ci \\", "  && npm test", "RUN --mount=type=secret,id=x cat x", "FROM c", "ARG COOLIFY_BUILD_SECRETS_HASH", "COPY . ."}
	if got, modified := withSecretMounts(dockerfile, "--mount=M"); !modified || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if keys := usedOutsideRun([]string{"FROM ${BASE}", "RUN echo $A", " ENV B=$B", "COPY $C.D /x", "LABEL x=$CC"}, []string{"BASE", "A", "B", "C", "C.D", "1X"}); !reflect.DeepEqual(keys, []string{"BASE", "C", "C.D"}) {
		t.Errorf("keys outside of RUN: %q", keys)
	}
}

func TestSuggestedKey(t *testing.T) {
	for key, want := range map[string]string{"my-var": "my_var", "1é": "_1__", "": "", "A.B": "A_B"} {
		if got := suggestedKey(key); got != want {
			t.Errorf("%q: got %q, want %q", key, got, want)
		}
	}
}

func TestDeploymentRechecksTheTokenThatFetchedTheSecrets(t *testing.T) {
	db, err := database.Open("sqlite:"+filepath.Join(t.TempDir(), "deploy.sqlite"), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`
 CREATE TABLE integration_tokens(id INTEGER,team_id INTEGER,restrict_to_environments BOOLEAN);
 CREATE TABLE environment_integration_token(integration_token_id INTEGER,environment_id INTEGER);
 INSERT INTO integration_tokens VALUES(5,7,true),(6,7,false);
 INSERT INTO environment_integration_token VALUES(5,9);`); err != nil {
		t.Fatal(err)
	}
	write := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}}
	u, _ := write.Joined(t.Context(), db)
	d := deployment{ctx: t.Context(), Deps: &live.Deps{Write: write}}
	d.team = 7
	d.application = u.New("application")
	if err := d.application.Fill(apiwrite.M("id", 1, "environment_id", 9)); err != nil {
		t.Fatal(err)
	}
	d.fetchedSources = map[string]int64{"default": 5}
	if err := attempt(func() { d.fetchSecrets("default") }); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DELETE FROM environment_integration_token"); err != nil {
		t.Fatal(err)
	}
	if err := attempt(func() { d.fetchSecrets("default") }); err == nil || err.kind != deploymentFailed || err.Error() != "The secret manager source is no longer available." {
		t.Fatalf("after revocation: %v", err)
	}
}
