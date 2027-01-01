package scheduler

import (
	"testing"
	"time"
)

func TestTheScheduleShowsTheNextRunOfEachEventInItsZone(t *testing.T) {
	budapest, err := time.LoadLocation("Europe/Budapest")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 27, 14, 6, 30, 0, time.UTC)
	got := describeAll([]event{
		{name: "broken", cron: "no cron"},
		delayed("PullChangelog", "0 2 * * *", budapest, time.Hour),
		command("uploads:clear", hourly, false, nil),
		{name: "cleanup:ssh-keys", cron: everyMinute},
	}, now)
	want := []struct{ name, zone, next string }{
		{"cleanup:ssh-keys", "UTC", "2026-12-27T14:07:00Z"},
		{"uploads:clear", "UTC", "2026-12-27T15:00:00Z"},
		{`App\Jobs\PullChangelog`, "Europe/Budapest", "2026-12-28T01:00:00Z"},
		{"broken", "UTC", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		next := ""
		if got[i].NextRunAt != nil {
			next = time.Unix(*got[i].NextRunAt, 0).UTC().Format(time.RFC3339)
		}
		if got[i].Name != w.name || got[i].Timezone != w.zone || next != w.next {
			t.Errorf("event %d: got %s in %s at %s, want %+v", i, got[i].Name, got[i].Timezone, next, w)
		}
	}
}
