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

// parsedVolumes parses the application and gives its volumes in the short syntax, "type:source:target" for the long syntax.
func parsedVolumes(parsed *php.Array) (volumes []string) {
	for _, volume := range collect(get(parsed, "services", "probe", "volumes")).Values() {
		if long, ok := volume.(*php.Array); ok {
			volume = getText(long, "type") + ":" + getText(long, "source") + ":" + getText(long, "target")
		}
		volumes = append(volumes, php.String(volume))
	}
	return volumes
}

func TestVolumeWithOnlyAContainerPath(t *testing.T) {
	const short = `["/data", "/srv/m/", "/tmp"]`
	const long = `[{type: volume, target: /data}, {type: volume, target: /cache}]`
	for _, tc := range []struct {
		version, written string
		want             []string
		files, volumes   int
	}{
		{"6", short, []string{"/data", "/srv/m/", "/tmp"}, 0, 0},
		{"6", long, []string{"volume::/data", "volume::/cache"}, 0, 0},
		{"6", `["/data/${FOLDER:-files}", "${DATA_PATH:-/data}"]`, []string{"/data/files", "/data"}, 0, 0},
		{"6", `[{type: volume, target: "${DATA_PATH:-/data}"}]`, []string{"volume::/data"}, 0, 0},
		{"5", short, []string{"/data:/data", "/srv/m:/srv/m/", "/tmp:/tmp"}, 2, 0},
		{"5", long, []string{"volume:anontest_:/data", "volume:anontest_:/cache"}, 0, 1},
	} {
		app := anonymousVolumeApplication(tc.written)
		app.ParsingVersion = tc.version
		for range 2 {
			parsed, err := ParseApplication(app, ApplicationParse{})
			if err != nil {
				t.Fatal(err)
			}
			if got := parsedVolumes(parsed); !slices.Equal(got, tc.want) {
				t.Errorf("version %s, %s: got %q, want %q", tc.version, tc.written, got, tc.want)
			}
		}
		if len(app.Files) != tc.files || len(app.Volumes) != tc.volumes || len(app.Warnings) != 0 {
			t.Errorf("version %s, %s: %d files, %d volumes, warnings %q", tc.version, tc.written, len(app.Files), len(app.Volumes), app.Warnings)
		}
	}
}

func TestAnonymousDockerSocketWarning(t *testing.T) {
	const warning = "The volume /var/run/docker.sock has no host path, so the container does not get the Docker socket of the server. To mount it, use /var/run/docker.sock:/var/run/docker.sock."
	const socket = "/var/run/docker.sock"
	const bind = socket + ":" + socket
	for _, tc := range []struct {
		version, written string
		want, warnings   []string
	}{
		{"6", `["/var/run/docker.sock"]`, []string{socket}, []string{warning}},
		{"6", `[{type: volume, target: /var/run/docker.sock}]`, []string{"volume::" + socket}, []string{warning}},
		{"6", `["/var/run/docker.sock", "/var/run/docker.sock"]`, []string{socket, socket}, []string{warning}},
		{"5", `["/var/run/docker.sock"]`, []string{bind}, nil},
		{"6", `["/var/run/docker.sock:/var/run/docker.sock"]`, []string{bind}, nil},
		{"6", `["/tmp", "/data"]`, []string{"/tmp", "/data"}, nil},
	} {
		app := anonymousVolumeApplication(tc.written)
		app.ParsingVersion = tc.version
		service := &Service{Resource: app.Resource}
		check := func(kind string, parsed *php.Array, warnings []string, err error) {
			if err != nil {
				t.Fatal(err)
			}
			if got := parsedVolumes(parsed); !slices.Equal(got, tc.want) || !slices.Equal(warnings, tc.warnings) {
				t.Errorf("%s version %s, %s: got %q, warnings %q, want %q, warnings %q", kind, tc.version, tc.written, got, warnings, tc.want, tc.warnings)
			}
		}
		parsed, err := ParseApplication(app, ApplicationParse{})
		check("application", parsed, app.Warnings, err)
		parsed, err = ParseService(service)
		check("service", parsed, service.Warnings, err)
	}
}
