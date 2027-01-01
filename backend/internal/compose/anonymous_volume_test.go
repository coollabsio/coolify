package compose

import (
	"slices"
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

func TestVolumeWithOnlyAContainerPath(t *testing.T) {
	const short = `["/data", "/srv/m/", "/tmp", "/var/run/docker.sock"]`
	const long = `[{type: volume, target: /data}, {type: volume, target: /cache}]`
	for _, tc := range []struct {
		version, written string
		want             []string
		files, volumes   int
	}{
		{"6", short, []string{"/data", "/srv/m/", "/tmp", "/var/run/docker.sock"}, 0, 0},
		{"6", long, []string{"volume::/data", "volume::/cache"}, 0, 0},
		{"6", `["/data/${FOLDER:-files}", "${DATA_PATH:-/data}"]`, []string{"/data/files", "/data"}, 0, 0},
		{"6", `[{type: volume, target: "${DATA_PATH:-/data}"}]`, []string{"volume::/data"}, 0, 0},
		{"5", short, []string{"/data:/data", "/srv/m:/srv/m/", "/tmp:/tmp", "/var/run/docker.sock:/var/run/docker.sock"}, 2, 0},
		{"5", long, []string{"volume:anontest_:/data", "volume:anontest_:/cache"}, 0, 1},
	} {
		app := anonymousVolumeApplication(tc.written)
		app.ParsingVersion = tc.version
		for range 2 {
			if got := parsedVolumes(t, app); !slices.Equal(got, tc.want) {
				t.Errorf("version %s, %s: got %q, want %q", tc.version, tc.written, got, tc.want)
			}
		}
		if len(app.Files) != tc.files || len(app.Volumes) != tc.volumes || len(app.Warnings) != 0 {
			t.Errorf("version %s, %s: %d files, %d volumes, warnings %q", tc.version, tc.written, len(app.Files), len(app.Volumes), app.Warnings)
		}
	}
}
