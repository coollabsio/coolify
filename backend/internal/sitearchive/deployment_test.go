package sitearchive

import "testing"

func TestExtractCommandStripsTheOnlyTopFolder(t *testing.T) {
	got := Archive{Gzip: true, Strip: 2}.ExtractCommand("/artifacts/a", "/artifacts/b c")
	if want := "tar -xzf '/artifacts/a' -C '/artifacts/b c' --no-same-owner --no-same-permissions --exclude=__MACOSX --exclude=.DS_Store --strip-components=2"; got != want {
		t.Errorf("got %s", got)
	}
}
