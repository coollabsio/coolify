package serverops

import (
	"testing"

	"app/internal/remote"
	"app/internal/servers/tunnel"
)

func TestCloudflaredDetachesWithoutBashForNonRootUser(t *testing.T) {
	for _, command := range []string{"docker rm -f coolify-cloudflared", "docker compose up -d --force-recreate --remove-orphans"} {
		got := remote.SudoLines([]string{tunnel.DetachedCommand(command)}, "deploy")[0]
		want := `sudo sh -c 'nohup setsid sh -c "sleep 2; ` + command + `" > /dev/null 2>&1 < /dev/null &'`
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
