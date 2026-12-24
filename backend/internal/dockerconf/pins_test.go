package dockerconf

import (
	"slices"
	"testing"

	"app/internal/phpserialize"
	"app/internal/remote"
)

func TestPullCommands(t *testing.T) {
	pins := []Pin{
		{image: "docker.io/library/redis:7.2", ref: "redis:7.2", pull: "docker.io/library/redis@sha256:aa"},
		{image: "docker.io/library/nginx:1", ref: "nginx:1", pull: "nginx@sha256:bb"},
	}
	want := []string{
		"echo 'Pulling the scanned build of redis:7.2.'",
		"docker pull 'docker.io/library/redis@sha256:aa' && docker tag 'docker.io/library/redis@sha256:aa' 'redis:7.2' || docker pull 'redis:7.2'",
	}
	if got := PullCommands(pins, DockerConfigPrefix(&remote.Server{User: "root"}), "redis:7.2"); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if got := PullCommands(pins, "", "redis:6"); len(got) != 0 {
		t.Errorf("a pin of another image: %q", got)
	}
}

func TestReadPins(t *testing.T) {
	stored, err := phpserialize.Parse(`a:1:{s:27:"docker.io/library/redis:7.2";a:2:{s:3:"ref";s:9:"redis:7.2";s:4:"pull";s:33:"docker.io/library/redis@sha256:aa";}}`)
	want := []Pin{{image: "docker.io/library/redis:7.2", ref: "redis:7.2", pull: "docker.io/library/redis@sha256:aa"}}
	if got := readPins(stored); err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v", got, err)
	}
	if got := readPins(nil); got != nil {
		t.Errorf("without pins: %q", got)
	}
}
