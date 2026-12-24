package application

import "testing"

// The results are those of strnatcasecmp() in PHP 8.5.
func TestCompareNaturalIsStrnatcasecmp(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"a9", "a10", -1}, {"A9", "a10", -1}, {"a", "A", 0}, {"01", "1", 0}, {"a01", "a1", -1}, {"a001", "a01", -1}, {"1.05", "1.5", -1},
		{"a01b", "a1", -1}, {"a 1", "a1", 0}, {"_X", "Z", 1}, {"", "a", -1}, {"", "", 0}, {"10000000000000000000001", "10000000000000000000000", 1},
	} {
		if got := compareNatural(c.a, c.b); got != c.want {
			t.Errorf("compareNatural(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := compareNatural(c.b, c.a); got != -c.want {
			t.Errorf("compareNatural(%q, %q) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}
