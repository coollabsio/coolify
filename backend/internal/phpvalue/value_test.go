package phpvalue

import (
	"encoding/json"
	"slices"
	"testing"
)

// Expected values come from PHP 8.4: json_encode(json_decode($raw, true)).
func TestDecodedArraysEncodeLikePHP(t *testing.T) {
	for raw, want := range map[string]string{
		`{}`:                       `[]`,
		`{"b":1.0,"a":{}}`:         `{"b":1.0,"a":[]}`,
		`{"0":"x","1":"y"}`:        `["x","y"]`,
		`{"1":"x","0":"y"}`:        `{"1":"x","0":"y"}`,
		`[{"a":null},[],"t",true]`: `[{"a":null},[],"t",true]`,
	} {
		value, err := Decode([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(value)
		if err != nil || string(got) != want {
			t.Errorf("%s encoded as %s, want %s", raw, got, want)
		}
	}
	for _, raw := range []string{``, `{`, `{"a":1} x`} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestKeyOrderAndPaths(t *testing.T) {
	m := New("10", 1, "9", 2, "b", 3, "B", 4)
	if got := m.Sort().Keys(); !slices.Equal(got, []string{"9", "10", "B", "b"}) {
		t.Fatalf("sorted %v", got)
	}
	m = New()
	m.SetPath("a.b.c", 1)
	m.SetPath("a.d", 2)
	m.Child("a").Delete("d")
	got, _ := json.Marshal(m)
	if string(got) != `{"a":{"b":{"c":1}}}` {
		t.Fatalf("nested %s", got)
	}
}
