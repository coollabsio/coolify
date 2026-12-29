package mcp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"app/internal/apiwrite"
)

func TestEveryToolHasHandler(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range meta().tools {
		names[tool.name] = true
		if tool.rest == nil && tools[tool.name] == nil {
			t.Errorf("the tool %s of server.json has no handler", tool.name)
		}
	}
	for name := range tools {
		if !names[name] {
			t.Errorf("server.json has no tool %s", name)
		}
	}
	if len(names) != len(meta().tools) || len(names) < 80 {
		t.Errorf("%d names for %d tools", len(names), len(meta().tools))
	}
}

// The replies use JSON_UNESCAPED_SLASHES and JSON_UNESCAPED_UNICODE.
func TestEncodeText(t *testing.T) {
	for want, value := range map[string]any{
		`{"a":"https://x/é \"q\" \\/"}`:  m("a", `https://x/é "q" \/`),
		`{"a":[],"b":{}}`:                m("a", m(), "b", emptyObject),
		"[\"\\u2028\U0001F600\\u0001\"]": []any{"\u2028\U0001F600\x01"},
		`[12,12.5,null]`:                 []any{12.0, 12.5, nil},
	} {
		if got, err := encodeText(value); err != nil || got != want {
			t.Errorf("got %s %v, want %s", got, err, want)
		}
	}
}

func TestBuildQuery(t *testing.T) {
	data, err := apiwrite.Decode([]byte(`{"a b":"x&y","n":null,"t":true,"f":false,"list":[1,"2"],"map":{"k":{"z":1.5}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := buildQuery(data.(fields)), "a+b=x%26y&t=1&f=0&list%5B0%5D=1&list%5B1%5D=2&map%5Bk%5D%5Bz%5D=1.5"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestLogSummary(t *testing.T) {
	entries := `[{"output":"one"},{"output":"secret","hidden":true},{"output":"two","type":"stderr"},{"output":" "},{"output":"three"}]`
	for _, test := range []struct {
		raw, want string
		lines     int
	}{
		{"", `{"available":false,"lines":0,"truncated":false,"text":null}`, 5},
		{entries, `{"available":true,"lines":3,"truncated":false,"text":"one\n[err] two\nthree"}`, 5},
		{entries, `{"available":true,"lines":1,"truncated":true,"text":"three"}`, 1},
		{"plain\r\ntext", `{"available":true,"lines":2,"truncated":false,"text":"plain\ntext"}`, 5},
	} {
		if got, _ := encodeText(logSummary(test.raw, test.lines)); got != test.want {
			t.Errorf("%q: got %s, want %s", test.raw, got, test.want)
		}
	}
}

func TestCheckOrigin(t *testing.T) {
	for origin, allowed := range map[string]bool{
		"": true, "https://coolify.example.com": true, "http://localhost:3000": true, "http://[::1]": true,
		"https://evil.example": false, "null": false, "http://coolify.example.com.evil.example": false,
	} {
		r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		if got := CheckOrigin(w, r, "https://coolify.example.com"); got != allowed || !allowed && w.Code != http.StatusForbidden {
			t.Errorf("%q: allowed %v with status %d", origin, got, w.Code)
		}
	}
}
