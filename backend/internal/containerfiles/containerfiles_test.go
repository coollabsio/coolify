package containerfiles

import (
	"reflect"
	"strings"
	"testing"
)

func TestChildPathStaysInTheFolder(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", "../etc", `a\b`, "a\x00b", "$(id)", "a;b", "`id`", "a|b", "a\nb"} {
		if path, err := ChildPath("/data", name); err == nil {
			t.Errorf("%q gives %q", name, path)
		}
	}
	for folder, want := range map[string]string{"/": "/a b.txt", "/data": "/data/a b.txt", "/data/": "/data/a b.txt"} {
		if path, err := ChildPath(folder, "a b.txt"); err != nil || path != want {
			t.Errorf("in %s: %q, %v", folder, path, err)
		}
	}
}

func TestUploadNameIsOneName(t *testing.T) {
	for name, want := range map[string]string{"a.txt": "a.txt", "../../etc/passwd": "passwd", `C:\files\a.txt`: "a.txt", ".env": ".env", "..": "", "": "", "a/..": "", "/": ""} {
		got, err := UploadName(name)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q gives %q, %v", name, got, err)
		}
	}
}

func TestListingKeepsTabsOutOfNames(t *testing.T) {
	entries := parseListing("regular file\t5\t100\t644\troot\troot\t./b.txt\ndirectory\t4096\t100\t755\troot\troot\t./z\nsymbolic link\t3\t100\t777\troot\troot\t./A\nregular file\t1\t1\t600\tu\tg\t./tab\there\nnonsense\n")
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Type+":"+entry.Name)
	}
	if want := []string{"dir:z", "symlink:A", "file:b.txt", "file:tab\there"}; !reflect.DeepEqual(names, want) {
		t.Errorf("got %q", names)
	}
}

func TestHelperGetsOnlyTheRightsOfTheContainerProcess(t *testing.T) {
	who, err := parseStatus("Name:\tnginx\nUid:\t0\t101\t0\t0\nGid:\t0\t102\t0\t0\nGroups:\t102 27 x\nCapPrm:\t0000000000000401\n")
	if err != nil || who.user != "101:102" || strings.Join(who.groups, ",") != "27" || strings.Join(who.caps, ",") != "CHOWN,NET_BIND_SERVICE" {
		t.Errorf("got %+v, %v", who, err)
	}
	if _, err := parseStatus("Uid:\t0; id\nGid:\t0\t0\nCapPrm:\t0\n"); err == nil {
		t.Error("a status without a numeric user is accepted")
	}
}

func TestLanguage(t *testing.T) {
	for name, want := range map[string]string{"a.yml": "yaml", "Dockerfile": "dockerfile", ".env.local": "ini", "README": "", "x.UNKNOWN": "", "a.JSON": "json"} {
		if got := Language(name); got != want {
			t.Errorf("%s is %q", name, got)
		}
	}
}
