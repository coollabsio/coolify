package servers

import "testing"

func TestScannerCacheString(t *testing.T) {
	for raw, want := range map[string]any{`s:4:"done";`: "done", `s:3:"界";`: "界", `s:1:"界";`: nil, `a:0:{}`: nil, `s:4:"done";x`: nil} {
		if cacheString(raw) != want {
			t.Fatal("invalid scanner state handling")
		}
	}
}
