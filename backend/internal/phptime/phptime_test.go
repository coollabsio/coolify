package phptime

import (
	"encoding/json"
	"os"
	"testing"
)

// The cases in testdata/php.json are the output of Carbon and calculateDuration().
func TestTimesReadAsInPHP(t *testing.T) {
	raw, err := os.ReadFile("testdata/php.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ At, Now, Ago, Short, Duration string }
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) < 300 {
		t.Fatal(len(cases), err)
	}
	for _, c := range cases {
		at, _ := Parse(c.At)
		now, _ := Parse(c.Now)
		if got := [3]string{Ago(at, now), Short(at, now), Duration(at, now)}; got != [3]string{c.Ago, c.Short, c.Duration} {
			t.Errorf("%s at %s: %q, PHP %q", c.At, c.Now, got, [3]string{c.Ago, c.Short, c.Duration})
		}
	}
	if at, ok := Parse("2026-07-01T10:20:30.123456Z"); !ok || InServerZone(at, "Europe/Budapest") != "2026-07-01 12:20:30 CEST" || InServerZone(at, "Nowhere") != "2026-07-01 10:20:30 UTC" {
		t.Error("server time zone")
	}
}

// The texts are the output of CarbonInterval::seconds($seconds)->cascade()->forHumans(['parts' => 2]).
func TestInWords(t *testing.T) {
	for seconds, want := range map[int64]string{
		1: "1 second", 3600: "1 hour", 3601: "1 hour 1 second", 3900: "1 hour 5 minutes", 7265: "2 hours 1 minute", 90061: "1 day 1 hour",
		604800: "1 week", 700000: "1 week 1 day", 3000000: "1 month 6 days", 40000000: "1 year 4 months",
	} {
		if got := InWords(seconds, 2); got != want {
			t.Errorf("%d seconds: %q, PHP %q", seconds, got, want)
		}
	}
}
