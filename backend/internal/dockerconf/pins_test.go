package dockerconf

import (
	"errors"
	"slices"
	"testing"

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

func TestSerializedText(t *testing.T) {
	// The length of a text counts bytes, and the text can hold quotes.
	r := reader{`a:2:{s:3:"ref";s:6:"a";"é";s:4:"pull";s:0:"";}`}
	got := map[string]string{}
	err := r.array(func(key string) (err error) { got[key], err = r.text(); return err })
	if err != nil || len(got) != 2 || got["ref"] != `a";"é` {
		t.Errorf("got %q, %v", got, err)
	}
	for _, broken := range []string{"", "i:1;", `a:1:{s:9:"ref";}`, `a:-1:{}`, `a:1:{s:1:"a";s:1:"b";`} {
		r := reader{broken}
		if err := r.array(func(string) error { _, err := r.text(); return err }); !errors.Is(err, errPins) {
			t.Errorf("%q: %v", broken, err)
		}
	}
}
