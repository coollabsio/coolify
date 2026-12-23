package phpvalue

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestParseURLMatchesPHP(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("requires PHP")
	}
	inputs := []string{"", "a", "a.test", "a.test:80", "a.test:80/x", "a.test:800000", "http://A.test", "http://a.test:8080/p/?q=1#f",
		"http://a.test:", "http://a.test:99999", "http://a.test:8a", "http://a.test:x", "http://", "http:///x", "http:a", "http:/a",
		"https://user:pw@h.test:1/x", "https://[::1]", "https://[::1]:80/", "//h.test/x", "//h.test:9/x", ":80", ":", "/x:1", "/x:1/y",
		"file:///c:/x", "file:///x", "a b://h", "http://a_b.test/ä", "http://a.test?x", "http://a.test?", "http://a.test#f:1", "ht!tp://h.test",
		"mailto:x@y", "x:12345", "x:123456/", "http://h.test:000080", "http://a\tb/", "http://@h.test", "http://h.test:0:7", "?a:b", "a/b:80", "a/b?c:80",
		"https://*.example.test:443", "1.2.3.4:80", "::1", "x?", "//", "//:80", "a:0"}
	cmd := exec.Command(php, "-r", `echo json_encode(array_map(function ($u) {
        $p = parse_url($u);
        return $p === false ? null : ["s" => $p["scheme"] ?? "", "h" => $p["host"] ?? "", "p" => $p["port"] ?? null, "path" => $p["path"] ?? "", "q" => $p["query"] ?? null];
    }, json_decode(stream_get_contents(STDIN))));`)
	raw, _ := json.Marshal(inputs)
	cmd.Stdin = strings.NewReader(string(raw))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	type parts struct {
		S, H, Path string
		P          *int
		Q          *string
	}
	var want []*parts
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatal(err)
	}
	for i, input := range inputs {
		u, ok := ParseURL(input)
		if ok != (want[i] != nil) {
			t.Errorf("%q parsed = %v, PHP %v", input, ok, want[i] != nil)
			continue
		}
		if !ok {
			continue
		}
		w := *want[i]
		if u.Scheme != w.S || u.Host != w.H || u.Path != w.Path || u.HasPort != (w.P != nil) || (w.P != nil && u.Port != *w.P) ||
			u.HasQuery != (w.Q != nil) || (w.Q != nil && u.Query != *w.Q) {
			t.Errorf("%q parsed as %+v, PHP %+v", input, u, w)
		}
	}
}
