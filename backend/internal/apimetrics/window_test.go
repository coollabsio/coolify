package apimetrics

import (
	"net/url"
	"testing"
	"time"
)

func TestMetricsWindow(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		query   string
		minutes int
		invalid string
	}{
		{"", 10, ""},
		{"minutes=10080", 10080, ""},
		{"from=2026-11-20T09:00:00Z&to=2026-11-20T10:00:01%2B00:00", 61, ""},
		{"from=2026-11-20T09:00:00Z&to=9999-12-31", 180, ""},
		{"from=2026-11-13T11:59:59Z", 0, "from"},
		{"minutes=10081", 0, "minutes"},
		{"from=2026-11-20T12:00:01Z", 0, "from"},
		{"to=2026-11-20T11:59:59Z&from=2026-11-20T11:59:59Z", 0, "to"},
		{"minutes=10&from=2026-11-20T11:59:59Z", 0, "minutes"},
		{"types[]=load", 0, "types"},
		{"types=cpu,gpu", 0, "types"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			values, err := url.ParseQuery(tc.query)
			if err != nil {
				t.Fatal(err)
			}
			got, failures := parseWindow(values, 7, true, now)
			if tc.invalid != "" {
				if len(failures[tc.invalid]) != 1 {
					t.Fatalf("expected error for %s, got %v", tc.invalid, failures)
				}
				return
			}
			if len(failures) != 0 || got.minutes != tc.minutes {
				t.Fatalf("got %+v, failures: %v", got, failures)
			}
		})
	}
}
