package storages

import (
	"testing"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/storages"
	"go.laravel.com/crypt"
)

func storageTarget(t *testing.T, kind string) *target {
	t.Helper()
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	p, err := access.ForSession(t.Context(), nil, 1, 1, "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &apiwrite.Call{Unit: &apiwrite.Unit{Ctx: t.Context(), Service: &apiwrite.Service{Crypt: key}}, P: p}
	model := kind
	if kind == "database" {
		model = "standalone_postgresql"
	}
	return &target{&apiwrite.Resource{Record: c.New(model)}, c, kind}
}

func TestFileChanges(t *testing.T) {
	for _, kind := range []string{"application", "service", "database"} {
		t.Run(kind, func(t *testing.T) {
			target := storageTarget(t, kind)
			for _, tc := range []struct {
				field   string
				value   any
				message string
			}{
				{"is_host_file", true, "Host file mounts are bind-only and cannot be edited."},
				{"is_directory", true, "Directory mounts do not have file content."},
				{"content", "[file too large to display]", "File on server is too large to edit."},
			} {
				s := &storage{target.call.New(fileKind), target.Record}
				if err := s.Set(tc.field, tc.value); err != nil {
					t.Fatal(err)
				}
				s.SetRaw("mount_path", "/legacy/../file")
				old := s.Get("content")
				err := target.change(apiwrite.Input{Map: apiwrite.M("content", "replace")}, s)
				reply, ok := apiwrite.Failure(err)
				if !ok || reply.Status != 422 || reply.Body.(*apiwrite.Map).Get("errors").(*apiwrite.Errors).FirstOf("content") != tc.message || s.Get("content") != old {
					t.Errorf("%s: unexpected edit result %v", tc.field, err)
				}
				if err := target.change(apiwrite.Input{Map: apiwrite.M("content", old, "mount_path", "/legacy/../file")}, s); err != nil {
					t.Errorf("unchanged %s: %v", tc.field, err)
				}
			}
		})
	}
}

func TestComposeVolumeEdits(t *testing.T) {
	for _, kind := range []string{"application", "service"} {
		target := storageTarget(t, kind)
		target.SetRaw("build_pack", "dockercompose")
		s := &storage{target.call.New(volumeKind), target.Record}
		err := target.change(apiwrite.Input{Map: apiwrite.M("mount_path", "/changed")}, s)
		if r, ok := apiwrite.Failure(err); !ok || r.Status != 422 || s.Raw("mount_path") != nil {
			t.Errorf("%s: mount change %v", kind, err)
		}
		if err := target.change(apiwrite.Input{Map: apiwrite.M("is_preview_suffix_enabled", true)}, s); err != nil || !apiwrite.Bool(s.Get("is_preview_suffix_enabled")) {
			t.Errorf("%s: suffix %v", kind, err)
		}
	}
}

func TestProtectedVolumeNames(t *testing.T) {
	for _, kind := range []string{"application", "database"} {
		target := storageTarget(t, kind)
		for field, value := range map[string]any{"is_external": true, "standalone_sqlite_id": int64(42)} {
			s := &storage{target.call.New(volumeKind), target.Record}
			s.SetRaw(field, value)
			s.SetRaw("name", "original")
			err := target.change(apiwrite.Input{Map: apiwrite.M("name", "changed")}, s)
			reply, ok := apiwrite.Failure(err)
			if !ok || reply.Status != 422 || !reply.Body.(*apiwrite.Map).Get("errors").(*apiwrite.Errors).Has("name") || s.Text("name") != "original" {
				t.Errorf("%s %s: %v", kind, field, err)
			}
		}
	}
}

func TestDeleteFiles(t *testing.T) {
	for _, kind := range []string{"application", "service", "database"} {
		target := storageTarget(t, kind)
		target.SetRaw("uuid", "resource")
		inside := storages.Workdir(target.Record) + "/app.conf"
		for _, tc := range []struct {
			path           string
			host, detached bool
			flag           any
			want           bool
		}{
			{inside, false, false, nil, true},
			{inside, false, false, "false", false},
			{inside, true, false, true, false},
			{inside, false, true, true, false},
			{inside + "-outside/../../other/file", false, false, true, false},
		} {
			rec := target.call.New(fileKind)
			rec.SetRaw("fs_path", tc.path)
			rec.SetRaw("is_host_file", tc.host)
			if tc.detached {
				rec.SetRaw("compose_status", "detached")
			}
			file, err := target.file(rec, target.Record)
			if err != nil {
				t.Fatal(err)
			}
			in := apiwrite.Input{Map: apiwrite.M()}
			if tc.flag != nil {
				in.Set("delete_files", tc.flag)
			}
			if got := deleteFiles(in, file); got != tc.want {
				t.Errorf("%s %+v got %v", kind, tc, got)
			}
		}
	}
}
