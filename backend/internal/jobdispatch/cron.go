package jobdispatch

import (
	"regexp"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

var aliases = map[string]string{
	"every_minute": "* * * * *", "hourly": "0 * * * *", "daily": "0 0 * * *",
	"weekly": "0 0 * * 0", "monthly": "0 0 1 * *", "yearly": "0 0 1 1 *",
}

var fixedHours = regexp.MustCompile(`^[0-9,-]+$`)

func location(name string) *time.Location {
	if name == "" || name == "Local" {
		return time.UTC
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return zone
}

// Only the five-field subset shared by both parsers is accepted. Do not
// allow a frequency to override the configured time zone.
func parse(frequency string) (cron.Schedule, bool) {
	if alias, ok := aliases[strings.TrimPrefix(frequency, "@")]; ok {
		frequency = alias
	}
	fields := strings.Fields(frequency)
	if len(fields) != 5 || len(frequency) > 256 || strings.ContainsAny(frequency, "@=") {
		return nil, false
	}
	schedule, err := cron.ParseStandard(frequency)
	if err != nil {
		return nil, false
	}
	return schedule, fixedHours.MatchString(fields[1])
}

// A skipped occurrence consumes its slot. Only the latest occurrence inside
// the ten-minute catch-up window is eligible. A repeated local hour is
// suppressed for fixed hours but not for continuous interval schedules.
func due(frequency string, zone *time.Location, now, last time.Time) time.Time {
	schedule, fixed := parse(frequency)
	if schedule == nil {
		return time.Time{}
	}
	earliest := now.Add(-10 * time.Minute)
	for at := now.Truncate(time.Minute); !at.Before(earliest) && at.After(last); at = at.Add(-time.Minute) {
		local := at.In(zone)
		if !schedule.Next(local.Add(-time.Second)).Equal(local) {
			continue
		}
		const layout = "2006-01-02 15:04"
		if fixed && local.Format(layout) == last.In(zone).Format(layout) {
			break
		}
		return at.UTC()
	}
	return time.Time{}
}
