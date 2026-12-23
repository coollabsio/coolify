package deployment

import (
	"encoding/json"
	"strings"
	"testing"

	"app/internal/golden"
)

// The registry stage concerns only the decision to issue a push.
func TestRegistryImageSharedWithDatabase(t *testing.T) {
	cases, err := golden.Load("../../../tests/Fixtures/golden/applications")
	if err != nil {
		t.Fatal(err)
	}
	allowed, denied := false, false
	for _, c := range cases {
		if !strings.HasPrefix(c.Name, "registry-image-of-other-project") {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			var f registryFixture
			data, err := json.Marshal(c.Fixture)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &f); err != nil {
				t.Fatal(err)
			}
			pushes := 0
			for _, call := range c.Expected.Calls {
				if strings.Contains(call.Script, "docker push ") {
					pushes++
				}
			}
			allowed = allowed || pushes == 1
			denied = denied || pushes == 0
			if got := f.allowPush(); got != (pushes == 1) || pushes > 1 {
				t.Errorf("allow=%v, expected %d pushes", got, pushes)
			}
		})
	}
	if !allowed || !denied {
		t.Fatal("need both registry decisions in golden fixtures")
	}
}

func TestImageRepository(t *testing.T) {
	for image, want := range map[string]string{
		"postgres:16":                         "docker.io/library/postgres",
		"index.docker.io/postgres@sha256:abc": "docker.io/library/postgres",
		"registry-1.docker.io/team/db:1":      "docker.io/team/db",
		"registry.hub.docker.com/team/db":     "docker.io/team/db",
		"localhost:5000/team/db:1":            "localhost:5000/team/db",
		"localhost/team/db":                   "localhost/team/db",
		"example.com/db:tag":                  "example.com/db",
	} {
		if got := imageRepository(image); got != want {
			t.Errorf("%s: got %q", image, got)
		}
	}
}
