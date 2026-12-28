package deploy

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/models"
)

// testdata/build.json has what the private methods of ApplicationDeploymentJob gave for each state.
type buildCase struct {
	Application, Settings, State map[string]any

	Files, Images []string // The files of a build in their order, and the build and production image names.
	Command, URL  string   // Of a healthcheck.

	Text, Error, File string // Of railpack.json. Text is Base64.
	Code              int

	Config    string // The path for railpack prepare.
	Variables [][2]string
}

func buildCases(t *testing.T, kind string, check func(t *testing.T, c buildCase)) {
	t.Helper()
	raw, err := os.ReadFile("testdata/build.json")
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]json.RawMessage
	var cases []buildCase
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(all[kind], &cases); err != nil || len(cases) == 0 {
		t.Fatal(len(cases), err)
	}
	for _, c := range cases {
		label, _ := json.Marshal([]any{c.Application, c.Settings, c.State, c.Text})
		t.Run(string(label), func(t *testing.T) { check(t, c) })
	}
}

func buildDeployment(t *testing.T, c buildCase) *deployment {
	t.Helper()
	unit := &apiwrite.Unit{Service: &apiwrite.Service{}}
	record := func(kind string, fields *apiwrite.Map, more map[string]any) *apiwrite.Record {
		rec := unit.New(kind)
		for key, value := range more {
			if number, ok := value.(float64); ok {
				value = int64(number)
			}
			fields.Set(key, value)
		}
		for _, key := range fields.Keys() {
			if err := rec.Set(key, fields.Get(key)); err != nil {
				t.Fatal(key, err)
			}
		}
		return rec
	}
	if custom, ok := c.Application["custom_nginx_configuration"].(string); ok {
		plain, _ := base64.StdEncoding.DecodeString(custom)
		c.Application["custom_nginx_configuration"] = string(plain)
	}
	d := &deployment{}
	d.application = record("application", apiwrite.M("uuid", "app0uuid", "git_branch", "main", "static_image", "nginx:alpine", "limits_cpus", "0", "health_check_method", "GET",
		"health_check_scheme", "http", "health_check_host", "localhost", "health_check_return_code", int64(200), "health_check_type", "http"), c.Application)
	// The build reads no other column.
	settings, _ := json.Marshal(c.Settings)
	d.setting = &models.ApplicationSetting{}
	if err := json.Unmarshal(settings, d.setting); err != nil {
		t.Fatal(err)
	}
	text := func(key, fallback string) string {
		if value, ok := c.State[key].(string); ok {
			return value
		}
		return fallback
	}
	d.uuid, d.commit, d.buildPack = "dep0uuid", text("commit", "abc123"), d.application.Text("build_pack")
	d.workdir, d.dockerfileLocation = "/artifacts/dep0uuid", "/Dockerfile"
	d.dockerImage, d.dockerImageTag = text("dockerImage", ""), text("dockerImageTag", "")
	d.addHosts, d.buildTarget, d.buildSecrets = text("addHosts", ""), text("buildTarget", ""), text("build_secrets", "")
	d.pullRequest = apiwrite.Int(c.State["pull_request_id"])
	d.forceRebuild, d.useBuildtimeLauncher = c.State["force_rebuild"] == true, c.State["useBuildtimeEnvironmentLauncher"] == true
	d.buildkit, d.dockerSecrets = c.State["dockerBuildkitSupported"] == true, c.State["dockerSecretsSupported"] == true
	d.generateImageNames()
	return d
}

func sameText(t *testing.T, what string, got, want any) {
	t.Helper()
	if got != want {
		t.Errorf("%s\n got %q\nwant %q", what, got, want)
	}
}

var writtenFile = regexp.MustCompile(`echo '\\''([A-Za-z0-9+/=]*)'\\'' \| base64 -d`)

func writtenFiles(commands []command) (files []string) {
	for _, c := range commands {
		if match := writtenFile.FindStringSubmatch(c.text); match != nil {
			content, _ := base64.StdEncoding.DecodeString(match[1])
			files = append(files, string(content))
		}
	}
	return files
}

func sameFiles(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

func TestBuildCommandsMatchPHP(t *testing.T) {
	buildCases(t, "build", func(t *testing.T, c buildCase) {
		d := buildDeployment(t, c)
		args := "--build-arg 'A'"
		if !d.dockerSecrets {
			args += " --build-arg 'COOLIFY_URL'"
		}
		files := []string{d.dockerBuild(d.mainBuild(), args)}
		if d.setting.IsStatic {
			files = append(files, writtenFiles(d.staticFilesBuild(args))...)
		}
		sameFiles(t, files, c.Files)
	})
	buildCases(t, "static", func(t *testing.T, c buildCase) {
		sameFiles(t, writtenFiles(buildDeployment(t, c).staticSiteBuild()), c.Files)
	})
}

func TestImageNamesMatchPHP(t *testing.T) {
	buildCases(t, "names", func(t *testing.T, c buildCase) {
		d := buildDeployment(t, c)
		sameFiles(t, []string{d.buildImageName, d.productionImageName}, c.Images)
	})
}

func TestHealthchecksMatchPHP(t *testing.T) {
	buildCases(t, "healthcheck", func(t *testing.T, c buildCase) {
		d := buildDeployment(t, c)
		sameText(t, "command", d.healthcheckCommand(), c.Command)
		sameText(t, "URL", d.healthcheckURL, c.URL)
	})
}

func TestRailpackCommandsMatchPHP(t *testing.T) {
	buildCases(t, "railpack", func(t *testing.T, c buildCase) {
		d := buildDeployment(t, c)
		d.secretsHashKey = "key"
		variables := php.NewArray()
		for _, pair := range c.Variables {
			variables.Set(pair[0], pair[1])
		}
		sameFiles(t, []string{d.railpackPrepareCommand(variables, c.Config), d.railpackBuildScript("img:1", variables)}, c.Files)
	})
}

func TestRailpackConfigMatchesPHP(t *testing.T) {
	buildCases(t, "railpackConfig", func(t *testing.T, c buildCase) {
		text, _ := base64.StdEncoding.DecodeString(c.Text)
		var config *php.Array
		if e := attempt(func() { config = railpackRepositoryConfig(string(text)) }); e != nil {
			sameText(t, "error", e.message, c.Error)
			sameText(t, "code", e.code, c.Code)
			return
		}
		sameText(t, "error", "", c.Error)
		file := ""
		if config.Len() > 0 {
			file = railpackConfigFile(config)
		}
		sameText(t, "file", file, c.File)
	})
}

func TestRailpackPackagesMatchPHP(t *testing.T) {
	raw, _ := os.ReadFile("testdata/build.json")
	var all struct{ Packages [][2]string }
	if err := json.Unmarshal(raw, &all); err != nil || len(all.Packages) == 0 {
		t.Fatal(err)
	}
	for _, pair := range all.Packages {
		sameText(t, pair[0], railpackPackages(pair[0]), pair[1])
	}
}
