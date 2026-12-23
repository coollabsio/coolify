package deployment

import (
	"strings"
	"testing"
)

func TestHelperUsesOnlyRecognizedHostBundles(t *testing.T) {
	for _, tc := range []struct {
		reply string
		mount bool
	}{
		{"/etc/ssl/certs/ca-certificates.crt", true},
		{"/etc/ssl/certs/unlisted.crt", false},
	} {
		t.Run(tc.reply, func(t *testing.T) {
			got := PlanHelper(map[string]any{
				"operation":   "application.deploy",
				"server":      map[string]any{"name": "test", "user": "root"},
				"versions":    map[string]any{"helper": "1.0.0"},
				"deployment":  map[string]any{"uuid": "build01"},
				"application": map[string]any{"uuid": "testapp", "build_pack": "dockerimage"},
				"server_replies": []any{
					map[string]any{"match": "docker version", "stdout": "20.10.0"},
					map[string]any{"match": "docker buildx version", "stdout": "not-available"},
					map[string]any{"match": "--help", "stdout": "supported"},
					map[string]any{"match": "echo $HOME", "stdout": "/root"},
					map[string]any{"match": "for f in", "stdout": tc.reply},
				},
			})
			if got.Error != nil {
				t.Fatal(*got.Error)
			}
			var start, install, workdir int
			for i, call := range got.Calls {
				switch {
				case strings.HasPrefix(call.Script, "docker run "):
					start = i
					if strings.Contains(call.Script, "--mount ") != tc.mount {
						t.Fatal("incorrect CA mount")
					}
					if tc.mount && !strings.Contains(call.Script, "--mount type=bind,source="+tc.reply+",target=/etc/ssl/certs/coolify-host-ca-certificates.crt,readonly") {
						t.Fatal("incorrect CA path or mode")
					}
				case strings.Contains(call.Script, "cat /etc/ssl/certs/coolify-host-ca-certificates.crt >> /etc/ssl/certs/ca-certificates.crt"):
					install = i
				case strings.Contains(call.Script, "mkdir -p /artifacts/"):
					workdir = i
				}
			}
			if start == 0 || workdir <= start || tc.mount != (install != 0) || tc.mount && !(start < install && install < workdir) {
				t.Fatal("helper startup order")
			}
		})
	}
}
