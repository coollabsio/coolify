package compose

import (
	"slices"
	"strings"
	"testing"

	"app/internal/compose/php"
)

func anonymousVolumeApplication(volumes string) *Application {
	return &Application{BuildPack: "dockercompose", Resource: Resource{
		UUID: "anontest", Name: "probe", Server: &Server{IP: "10.0.0.1"}, Network: "coolify", Generator: RandomGenerator{},
		ComposeRaw: "services:\n  probe:\n    image: alpine\n    volumes: " + volumes + "\n",
	}}
}

// parsedVolumes parses the application and gives its volumes in the short syntax, "type:target" for the long syntax.
func parsedVolumes(t *testing.T, app *Application) (volumes []string) {
	t.Helper()
	parsed, err := ParseApplication(app, ApplicationParse{})
	if err != nil {
		t.Fatal(err)
	}
	for _, volume := range collect(get(parsed, "services", "probe", "volumes")).Values() {
		if long, ok := volume.(*php.Array); ok {
			volume = getText(long, "type") + ":" + getText(long, "source") + ":" + getText(long, "target")
		}
		volumes = append(volumes, php.String(volume))
	}
	return volumes
}

func TestVolumeWithOnlyAContainerPathIsAnonymous(t *testing.T) {
	for written, want := range map[string][]string{
		`["/data", "/srv/m", "/tmp", "/var/run/docker.sock"]`: {"/data", "/srv/m", "/tmp", "/var/run/docker.sock"},
		`["${DATA:-/data}"]`: {"/data"},
		`[{type: volume, target: /data}, {type: volume, target: /cache}]`: {"volume::/data", "volume::/cache"},
	} {
		app := anonymousVolumeApplication(written)
		if got := parsedVolumes(t, app); !slices.Equal(got, want) {
			t.Errorf("%s: got %q", written, got)
		}
		if len(app.Files) != 0 || len(app.Volumes) != 0 {
			t.Errorf("%s: got %d files and %d volumes", written, len(app.Files), len(app.Volumes))
		}
	}
}

func TestSavedMountOfAnAnonymousVolumeStays(t *testing.T) {
	app := anonymousVolumeApplication(`["/data"]`)
	app.Files = []*File{{FsPath: "/data", MountPath: "/data", IsDirectory: true, PreviewSuffix: true}}
	if got := parsedVolumes(t, app); !slices.Equal(got, []string{"/data:/data"}) {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(strings.Join(app.Warnings, "\n"), "/data") {
		t.Errorf("no warning: %q", app.Warnings)
	}
	app.Files = nil
	if got := parsedVolumes(t, app); !slices.Equal(got, []string{"/data"}) || len(app.Warnings) != 0 {
		t.Errorf("got %q with warnings %q after the storage was deleted", got, app.Warnings)
	}

	app = anonymousVolumeApplication(`[{type: volume, target: /data}]`)
	app.Volumes = []*Volume{{Name: "anontest_", MountPath: "/data"}}
	if got := parsedVolumes(t, app); !slices.Equal(got, []string{"volume:anontest_:/data"}) {
		t.Errorf("got %q", got)
	}
}

func TestContainerWithAHostDirectoryAtAnAnonymousVolume(t *testing.T) {
	const line = `{"service":"app","name":"/app-stack","imageVolumes":null,"mounts":[{"Type":"bind","Source":"/data","Destination":"/data"}]}`
	for volume, want := range map[string][]RemovedVolume{
		`/data`:                         {{"app-stack", "/data"}},
		`{type: volume, target: /data}`: {{"app-stack", "/data"}},
		`"/data:/data"`:                 nil,
		`{type: bind, source: /data, target: /data}`: nil,
	} {
		services := Services("services:\n  app:\n    volumes: [" + volume + "]\n")
		if got := ContainersWithRemovedVolumes(line, services, "stack", nil); !slices.Equal(got, want) {
			t.Errorf("%s: got %v", volume, got)
		}
	}
}
