package gitclone

import (
	"database/sql"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"

	"app/internal/apiwrite"
	"go.laravel.com/crypt"
)

var sshPort = regexp.MustCompile(` -p \d+ -o Port=\d+`)

var testSources = map[string]*Access{
	"none":   {},
	"ghpub":  {Source: &Source{Class: GithubApp, HTMLURL: "https://github.com"}, Public: true},
	"gh":     {Source: &Source{Class: GithubApp, HTMLURL: "https://github.example.com:8443", User: "bot"}, User: "x-access-token", Token: "gh's +/t"},
	"gl":     {Source: &Source{Class: GitlabApp, HTMLURL: "https://gl.example.com:8443/sub/", User: "git", Port: sql.NullInt64{Int64: 2222, Valid: true}}, User: "oauth2", Token: "tok/ +"},
	"gt":     {Source: &Source{Class: GiteaApp, HTMLURL: "http://gt.example.com"}, User: "oauth2", Token: "tok/ +"},
	"glkey":  {Source: &Source{Class: GitlabApp, HTMLURL: "https://gl.example.com", User: "git"}, Key: new("KEY\nit's\n")},
	"gtkey":  {Source: &Source{Class: GiteaApp, HTMLURL: "https://gt.example.com", User: "git"}, Key: new("KEY\nit's\n")},
	"glnone": {Source: &Source{Class: GitlabApp, HTMLURL: "https://gl.example.com", User: "git"}},
}

// The commands in testdata/imports.json come from Application::generateGitImportCommands().
func TestImportHasTheCommandsOfPHP(t *testing.T) {
	raw, err := os.ReadFile("testdata/imports.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Source, Repository, Type, Commit, Branch, URL string
		Key                                           *int64
		Username, Password                            *string
		Shallow, Submodules, LFS, Untrusted           bool
		PullRequest                                   int64 `json:"pull_request"`
		Commands                                      [][2]any
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	encrypter, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	unit := &apiwrite.Unit{Service: &apiwrite.Service{Crypt: encrypter}}
	for _, test := range cases {
		app := unit.New("application")
		values := apiwrite.M("git_repository", test.Repository, "git_branch", "ma'in", "git_commit_sha", "HEAD")
		if test.Username != nil {
			values.Set("git_https_username", *test.Username)
		}
		if test.Password != nil {
			values.Set("git_https_password", *test.Password)
		}
		for _, field := range values.Keys() {
			if err := app.Set(field, values.Get(field)); err != nil {
				t.Fatal(err)
			}
		}
		access := *testSources[test.Source]
		access.app = app
		if access.DeployKey = test.Key != nil; access.DeployKey {
			access.User, access.Key = "", new("KEY\nit's\n")
		}
		access.Repository, access.Port = address(test.Repository, access.DeployKey, access.Source)
		plan := Import{ID: "dep1", Application: app, Access: access, PullRequest: test.PullRequest, Provider: test.Type, Commit: test.Commit,
			Untrusted: test.Untrusted, Shallow: test.Shallow, Submodules: test.Submodules, LFS: test.LFS}.Plan()
		var want []Command
		for _, command := range test.Commands {
			// PHP gives the port to the command, see TestTheSSHPortCountsOnlyForTheHostOfTheRepository.
			want = append(want, Command{Text: sshPort.ReplaceAllString(command[0].(string), ""), Secret: command[1].(bool)})
		}
		if !slices.Equal(plan.Commands, want) || plan.Branch != test.Branch || plan.Repository != test.URL {
			t.Errorf("%s %s, pull request %d of %q, commit %s, untrusted %t:\ngot  %v\nwant %v\nbranch %s, want %s\naddress %s, want %s", test.Source, test.Repository,
				test.PullRequest, test.Type, test.Commit, test.Untrusted, plan.Commands, want, plan.Branch, test.Branch, plan.Repository, test.URL)
		}
	}
}
