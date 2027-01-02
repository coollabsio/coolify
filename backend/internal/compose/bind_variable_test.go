package compose

import "testing"

func TestLongBindStoresDirectoryOfResourceVariable(t *testing.T) {
	app := &Application{BuildPack: "dockercompose", Resource: Resource{
		UUID: "bindtest", Name: "probe", Server: &Server{IP: "10.0.0.1"}, Network: "coolify", Generator: RandomGenerator{},
		ComposeRaw: "services:\n  probe:\n    image: alpine\n    volumes:\n      - type: bind\n        source: '${UPLOAD_PATH}/images'\n        target: /images\n",
		Variables:  []*Variable{{ID: 1, Key: "UPLOAD_PATH", Value: ptr("/srv/upload/"), IsRuntime: true}},
	}}
	if _, err := ParseApplication(app, ApplicationParse{}); err != nil {
		t.Fatal(err)
	}
	if len(app.Files) != 1 {
		t.Fatalf("expected one directory, got %d", len(app.Files))
	}
	if got := app.Files[0].FsPath; got != "/srv/upload/images" {
		t.Fatalf("backup path %q", got)
	}
}
