package deploy

import (
	"strings"
	"testing"
)

func TestRemoteCommitSkipsWarningsOfGit(t *testing.T) {
	commit := strings.Repeat("a1", 20)
	for output, want := range map[string]string{
		commit + "\trefs/heads/main\n": commit,
		"warning: redirecting to https://x/" + commit + "/ " + commit + " \t refs/x": commit,
		"warning" + commit + "\tx":  "",
		commit + "b\tx":             "",
		commit + " refs/heads/main": "",
	} {
		got := ""
		if match := remoteCommit.FindStringSubmatch(output); match != nil {
			got = match[1]
		}
		if got != want {
			t.Errorf("%q: got %q", output, got)
		}
	}
}

func TestSeccompMountsOnlyFilesWithAnExactPath(t *testing.T) {
	for options, want := range map[string]string{
		"--security-opt seccomp=/etc/a.json --security-opt seccomp:/etc/b.json --security-opt seccomp=/etc/a.json": "--mount 'type=bind,source=/etc/a.json,target=/etc/a.json,readonly' --mount 'type=bind,source=/etc/b.json,target=/etc/b.json,readonly'",
		"--security-opt seccomp=/etc/../b.json --security-opt seccomp=unconfined":                                  "",
		"--cap-add NET_ADMIN": "",
	} {
		if got := seccompMounts(options); got != want {
			t.Errorf("%s: got %s", options, got)
		}
	}
}
