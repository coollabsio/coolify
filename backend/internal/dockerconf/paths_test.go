package dockerconf

import "testing"

func TestHostPath(t *testing.T) {
	directories := []string{"/data/coolify/databases/db", "/data/coolify/other/"}
	for _, c := range []struct{ path, want, directory, err string }{
		{path: "./conf/a.cnf", want: "/data/coolify/databases/db/conf/a.cnf", directory: "/data/coolify/databases/db"},
		{path: "a//b/../c", want: "/data/coolify/databases/db/a/c", directory: "/data/coolify/databases/db"},
		{path: "/data/coolify/other/x", want: "/data/coolify/other/x", directory: "/data/coolify/other"},
		{path: "/etc/my.cnf", want: "/etc/my.cnf"},
		{path: "/data/coolify/databases/db2", want: "/data/coolify/databases/db2"},
		{path: "../db2/a", err: "Invalid storage path: a relative path must stay inside the resource directory."},
		{path: "/etc/../root/a", err: "Invalid storage path: '.' and '..' segments are not allowed."},
		{path: "/..", err: "Invalid path: resolved path escapes the base directory."},
		{path: "/", err: "Invalid storage path: the root directory cannot be mounted."},
		{path: "~/a", err: "Invalid storage path: use an absolute path instead of ~."},
		{path: " ", err: "Invalid storage path: the path is empty."},
		{path: `/a\b`, err: "Invalid path: backslash directory separators are not allowed."},
		{path: "/a;reboot", err: "Invalid storage path: contains forbidden character ';' (command separator). Shell metacharacters are not allowed for security reasons."},
	} {
		got, directory, err := HostPath(directories, c.path)
		message := ""
		if err != nil {
			message = err.Error()
		}
		if got != c.want || directory != c.directory || message != c.err {
			t.Errorf("HostPath(%q) = %q, %q, %q", c.path, got, directory, message)
		}
	}
}

func TestStoragePath(t *testing.T) {
	for path, want := range map[string]string{"./a": "/w/a", "a/b": "/w/a/b", ".": "/w", " /etc/x ": "/etc/x", "~/x": "~/x", "../x": "/w/./x"} {
		if got := StoragePath("/w/", path); got != want {
			t.Errorf("StoragePath(%q) = %q, want %q", path, got, want)
		}
	}
}
