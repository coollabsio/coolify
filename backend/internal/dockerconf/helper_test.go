package dockerconf

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPinnedHelperIsTheFirstChannel(t *testing.T) {
	root := t.TempDir()
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(root, "upstream.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"sentinel":{"version":"9.9.9"},"helper":{"stable":{"version":"1.0.12"},"beta":{"version":"1.1.0"}}}`)
	if version, err := pinnedHelper(root); err != nil || version != "1.0.12" {
		t.Fatalf("got %q, %v", version, err)
	}
	write(`{"helper":{}}`)
	if version, err := pinnedHelper(root); err == nil {
		t.Fatalf("got %q without an error", version)
	}
}

func TestRailpackBuilderMountsTheBuildxDirectoryOfTheHost(t *testing.T) {
	const image = "docker.io/coollabsio/coolify-helper:1.0.12"
	want := func(source string) string {
		return "docker run --rm -v " + source + ":/root/.docker/buildx -v /var/run/docker.sock:/var/run/docker.sock " + image +
			" bash -c 'exec 9>/root/.docker/buildx/coolify-railpack.lock; if flock -s 9; then :; else exit $?; fi; docker buildx prune -f; status=$?; " +
			"if flock -n -x 9; then DOCKER_CONFIG=/root/.docker docker buildx stop coolify-railpack >/dev/null 2>&1; fi; exit $status' 2>/dev/null || true"
	}
	for _, c := range []struct {
		env       string
		localhost bool
		source    string
	}{{"production", true, "$HOME/.docker/buildx"}, {"local", false, "$HOME/.docker/buildx"}, {"local", true, "coolify-buildx"}} {
		t.Setenv("APP_ENV", c.env)
		if got := RailpackBuilder(c.localhost, image, "docker buildx prune -f"); got != want(c.source) {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}

func TestBindPath(t *testing.T) {
	for source, want := range map[string]string{
		"/srv/a/./b/../c": "/srv/a/c",
		`/srv/a\b c`:      `/srv/a\b c`,
		"/srv/$(id)":      "",
		"/srv/a;b":        "",
		"/srv/a\nb":       "",
	} {
		got, err := BindPath(source)
		if got != want || (err != nil) != (want == "") {
			t.Errorf("%q: got %q, %v", source, got, err)
		}
	}
}

func TestPullAllCommandsPullsEachPin(t *testing.T) {
	pins := []Pin{{image: "redis", ref: "redis:7", pull: "redis@sha256:a"}, {image: "nginx", ref: "nginx:1", pull: "nginx@sha256:b"}}
	want := []string{
		"echo 'Pulling the scanned build of redis:7.'", "docker pull 'redis@sha256:a' && docker tag 'redis@sha256:a' 'redis:7' || docker pull 'redis:7'",
		"echo 'Pulling the scanned build of nginx:1.'", "docker pull 'nginx@sha256:b' && docker tag 'nginx@sha256:b' 'nginx:1' || docker pull 'nginx:1'",
	}
	if got := PullAllCommands(pins, ""); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}
