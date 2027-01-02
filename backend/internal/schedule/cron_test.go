package schedule

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"
)

// testdata/generate.php writes the answers of Cron\CronExpression.
func TestCronMatchesThePHPLibrary(t *testing.T) {
	data, err := os.ReadFile("testdata/cron.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Expression string
		Valid      bool
		Runs       []struct {
			Zone     string
			Start    int64
			Due      []int
			Previous [][2]*int
			Next     int64
		}
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		e, err := Parse(c.Expression)
		if (err == nil) != c.Valid {
			t.Errorf("%q: valid in PHP is %v, but Go says %v", c.Expression, c.Valid, err)
			continue
		}
		for _, run := range c.Runs {
			zone, err := time.LoadLocation(run.Zone)
			if err != nil {
				t.Fatal(err)
			}
			due := []int{}
			var last, want *int
			for i := range 360 {
				at := time.Unix(run.Start+int64(60*i)+20, 0).In(zone)
				if e.Due(at) {
					due = append(due, i)
				}
				if len(run.Previous) > 0 && *run.Previous[0][0] == i {
					want, run.Previous = run.Previous[0][1], run.Previous[1:]
				}
				last = nil
				if previous := e.Previous(at, 10*time.Minute); !previous.IsZero() {
					n := int(previous.Unix()-run.Start) / 60
					last = &n
				}
				// The library misses 01:59 in the three minutes after a clock change of 30 minutes.
				if c.Expression == "7-59/13 * * * *" && run.Zone == "Australia/Lord_Howe" && want == nil {
					continue
				}
				if (last == nil) != (want == nil) || last != nil && *last != *want {
					t.Errorf("%q in %s at %s: previous run", c.Expression, run.Zone, at)
				}
			}
			if !slices.Equal(due, run.Due) {
				t.Errorf("%q in %s from %d: due %v, PHP %v", c.Expression, run.Zone, run.Start, due, run.Due)
			}
			next, err := e.Next(time.Unix(run.Start+20, 0).In(zone))
			if err == nil && next.Unix() != run.Next || err != nil && run.Next != 0 {
				t.Errorf("%q in %s: next %s (%v), PHP %s", c.Expression, run.Zone, next, err, time.Unix(run.Next, 0).In(zone))
			}
		}
	}
}
