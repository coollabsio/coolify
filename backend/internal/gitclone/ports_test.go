package gitclone

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/apiwrite"
)

// The real git clones a repository with a submodule, and the real SSH client resolves the port of each connection. The
// stub of ssh only replaces the network.
func TestTheSSHPortCountsOnlyForTheHostOfTheRepository(t *testing.T) {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("needs the SSH client")
	}
	for _, test := range []struct{ name, repository, submodule, want string }{
		{"submodule on the default port", "git@main.example.com:2222/org/main.git", "git@other.example.com:org/lib.git", "main.example.com 2222, other.example.com 22"},
		{"submodule on its own port", "ssh://git@main.example.com:2222/org/main.git", "ssh://git@other.example.com:2200/org/lib.git", "main.example.com 2222, other.example.com 2200"},
		{"repository on the default port", "git@main.example.com:org/main.git", "ssh://git@other.example.com:2200/org/lib.git", "main.example.com 22, other.example.com 2200"},
		{"submodule on the same host", "git@main.example.com:2222/org/main.git", "git@main.example.com:org/lib.git", "main.example.com 2222, main.example.com 2222"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			run := func(script string) {
				t.Helper()
				command := exec.Command("bash", "-c", "set -e\n"+script)
				command.Dir = dir
				command.Env = append(os.Environ(), "HOME="+dir, "PATH="+dir+"/bin:"+os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1",
					"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
				if out, err := command.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
			}
			run(`mkdir -p bin org
git init -q -b main lib && git -C lib commit -q --allow-empty -m lib && git clone -q --bare lib org/lib.git
git init -q -b main main && cd main && git -c protocol.file.allow=always submodule --quiet add ../org/lib.git lib
git config -f .gitmodules submodule.lib.url '` + test.submodule + `' && git add . && git commit -q -m main && cd .. && git clone -q --bare main org/main.git
cat > bin/ssh <<'STUB'
#!/bin/bash
` + ssh + ` -G "$@" | awk '$1 == "host" { host = $2 } $1 == "port" { port = $2 } END { print host, port }' >> "$HOME/connections"
cd "$HOME" && eval "$(printf '%s' "${@: -1}" | sed "s#'/*org/#'org/#")"
STUB
chmod +x bin/ssh`)

			app := (&apiwrite.Unit{Service: &apiwrite.Service{}}).New("application")
			for field, value := range map[string]string{"git_repository": test.repository, "git_branch": "main"} {
				if err := app.Set(field, value); err != nil {
					t.Fatal(err)
				}
			}
			access := Access{DeployKey: true, Key: new("KEY"), app: app}
			access.Repository, access.Port = address(test.repository, true, nil)
			i := Import{ID: "dep1", Application: app, Access: access, Submodules: true}
			key := SSHWithKey(i.ID)
			script := SetupHelper(i.ID, access.SSHHost(), nil, nil) + "\n" + i.clone(key, key, "git", access.Repository, "HEAD", false)
			run(strings.NewReplacer("/root/.ssh", dir+"/.ssh", i.Directory(), dir+"/checkout").Replace(script))

			log, err := os.ReadFile(filepath.Join(dir, "connections"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.ReplaceAll(strings.TrimSpace(string(log)), "\n", ", "); got != test.want {
				t.Errorf("git connected to %s, want %s", got, test.want)
			}
		})
	}
}
