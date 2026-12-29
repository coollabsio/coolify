package php

import "testing"

func TestStringAndNumbers(t *testing.T) {
	for _, c := range []struct {
		value any
		want  string
	}{
		{1.0, "1"}, {0.1, "0.1"}, {1e25, "1.0E+25"}, {1.5e-7, "1.5E-7"}, {true, "1"}, {false, ""}, {nil, ""}, {-4, "-4"},
	} {
		if got := String(c.value); got != c.want {
			t.Errorf("String(%v): got %q, want %q", c.value, got, c.want)
		}
	}
	for _, c := range []struct {
		text    string
		number  int
		numeric bool
	}{
		{"12abc", 12, false}, {"0x1A", 0, false}, {" 7", 7, true}, {"1e2", 100, true}, {"-3.9", -3, true}, {"", 0, false},
	} {
		if number, numeric := Int(c.text), IsNumeric(c.text); number != c.number || numeric != c.numeric {
			t.Errorf("%q: got %d %v, want %d %v", c.text, number, numeric, c.number, c.numeric)
		}
	}
}

func TestLooseEqual(t *testing.T) {
	for _, c := range []struct {
		a, b any
		want bool
	}{
		{"10", "10.0", true}, {"1e3", "1000", true}, {"abc", 0, false}, {"5", " 5", true}, {"a", "A", false}, {nil, "", true}, {"0", false, true},
	} {
		if got := LooseEqual(c.a, c.b); got != c.want {
			t.Errorf("%#v == %#v: got %v", c.a, c.b, got)
		}
	}
}

func TestSlug(t *testing.T) {
	for text, want := range map[string]string{"Hello Wörld_x": "hello-world-x", "a.b/c": "abc", "--x--": "x"} {
		if got := Slug(text); got != want {
			t.Errorf("Slug(%q): got %q, want %q", text, got, want)
		}
	}
}

// A PHP array keeps the insertion order, turns "8" into the key 8, and appends after the highest key.
func TestArray(t *testing.T) {
	array := Map("b", 1, "8", "x", "a", 2)
	array.Append("next")
	array.Set("b", 3)
	array.Delete("a")
	array.Set("a", 4)
	if got, want := EncodeJSON(array), `{"b":3,"8":"x","9":"next","a":4}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := EncodeJSON(DecodeJSON("{\"b\":[1,\"/\u00e9\"],\"a\":{}}")), `{"b":[1,"\/`+"\\u00e9"+`"],"a":[]}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestEncodeFloats(t *testing.T) {
	if got, want := EncodeJSON(List(1.0, 0.1, 1e16, 1e17, 1.5e-7)), "[1,0.1,10000000000000000,1.0e+17,1.5e-7]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestParseURL(t *testing.T) {
	parts, ok := ParseURL("https://u:p@h.example:81/p?q=1#f")
	if !ok || *parts.Host != "h.example" || *parts.Port != 81 || *parts.User != "u" || *parts.Pass != "p" || *parts.Path != "/p" || *parts.Query != "q=1" || *parts.Fragment != "f" {
		t.Errorf("got %+v", parts)
	}
	if _, ok := ParseURL("http:///x"); ok {
		t.Error("http:///x is not a URL")
	}
}
