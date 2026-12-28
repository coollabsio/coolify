// Package phptime formats times as Carbon and the helpers in bootstrap/helpers/timezone.php do.
package phptime

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
)

// DateTime is the text of a time in a column without a time zone, as Eloquent writes it.
func DateTime(t time.Time) string { return t.UTC().Format(time.DateTime) }

// Parts is a DateInterval between two times.
type Parts struct {
	Years, Months, Days, Hours, Minutes, Seconds int
	TotalDays                                    int
	Past                                         bool // from is after to, as DateInterval::$invert.
}

// Between is $from->diff($to) in whole seconds.
func Between(from, to time.Time) Parts {
	from, to = from.UTC().Truncate(time.Second), to.UTC().Truncate(time.Second)
	p := Parts{}
	if from.After(to) {
		from, to, p.Past = to, from, true
	}
	p.TotalDays = int(to.Sub(from) / (24 * time.Hour))
	p.Years, p.Months, p.Days = to.Year()-from.Year(), int(to.Month()-from.Month()), to.Day()-from.Day()
	p.Hours, p.Minutes, p.Seconds = to.Hour()-from.Hour(), to.Minute()-from.Minute(), to.Second()-from.Second()
	borrow := func(low, high *int, size int) {
		if *low < 0 {
			*low, *high = *low+size, *high-1
		}
	}
	borrow(&p.Seconds, &p.Minutes, 60)
	borrow(&p.Minutes, &p.Hours, 60)
	borrow(&p.Hours, &p.Days, 24)
	// PHP borrows the days of the month before the later time, or of the month of the earlier one when it goes back in time.
	month, step := time.Date(to.Year(), to.Month()-1, 1, 0, 0, 0, 0, time.UTC), -1
	if p.Past {
		month, step = time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC), 1
	}
	for p.Days < 0 {
		p.Days, p.Months = p.Days+month.AddDate(0, 1, -1).Day(), p.Months-1
		month = month.AddDate(0, step, 0)
	}
	borrow(&p.Months, &p.Years, 12)
	return p
}

func (p Parts) largest() (count int, unit, short string) {
	switch {
	case p.Years > 0:
		return p.Years, "year", "yr"
	case p.Months > 0:
		return p.Months, "month", "mo"
	case p.Days >= 7:
		return p.Days / 7, "week", "w"
	case p.Days > 0:
		return p.Days, "day", "d"
	case p.Hours > 0:
		return p.Hours, "hour", "h"
	case p.Minutes > 0:
		return p.Minutes, "minute", "m"
	}
	return p.Seconds, "second", "s"
}

// Ago is $time->diffForHumans(), for example "3 minutes ago".
func Ago(t, now time.Time) string {
	p := Between(t, now)
	count, unit, _ := p.largest()
	if count != 1 {
		unit += "s"
	}
	if p.Past {
		return strconv.Itoa(count) + " " + unit + " from now"
	}
	return strconv.Itoa(count) + " " + unit + " ago"
}

// Short is $time->diffForHumans(syntax: DIFF_ABSOLUTE, short: true), for example "3m".
func Short(t, now time.Time) string {
	count, _, short := Between(t, now).largest()
	if count > 1 && short == "yr" {
		short = "yrs"
	}
	if count > 1 && short == "mo" {
		short = "mos"
	}
	return strconv.Itoa(count) + short
}

// Duration is calculateDuration().
func Duration(start, end time.Time) string {
	p := Between(start, end)
	out := fmt.Sprintf("%02dm %02ds", p.Minutes, p.Seconds)
	if p.TotalDays > 0 || p.Hours > 0 {
		out = fmt.Sprintf("%02dh ", p.Hours) + out
	}
	if p.TotalDays > 0 {
		out = fmt.Sprintf("%dd ", p.Days) + out
	}
	return out
}

// InWords is CarbonInterval::seconds($seconds)->cascade()->forHumans(['parts' => $parts]). A month has 4 weeks there.
func InWords(seconds int64, parts int) string {
	const day = 86400
	var words []string
	for _, unit := range []struct {
		name string
		size int64
	}{{"year", 336 * day}, {"month", 28 * day}, {"week", 7 * day}, {"day", day}, {"hour", 3600}, {"minute", 60}, {"second", 1}} {
		if count := seconds / unit.size; count > 0 && len(words) < parts {
			word := strconv.FormatInt(count, 10) + " " + unit.name
			if count > 1 {
				word += "s"
			}
			words = append(words, word)
		}
		seconds %= unit.size
	}
	if len(words) == 0 {
		return "0 seconds"
	}
	return strings.Join(words, " ")
}

// ISO is toIso8601String() in UTC.
func ISO(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05-07:00") }

// Zone is the time zone of a server, or UTC when it has none or a wrong one.
func Zone(name string) *time.Location {
	if zone := apiwrite.Timezone(name); zone != nil {
		return zone
	}
	return time.UTC
}

// InServerZone is formatDateInServerTimezone().
func InServerZone(t time.Time, timezone string) string {
	return t.In(Zone(timezone)).Format("2006-01-02 15:04:05 MST")
}

// Parse reads a time column or an ISO time, as Carbon::parse() does.
func Parse(text string) (time.Time, bool) {
	text = strings.TrimSpace(text)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05Z07", time.DateOnly} {
		if t, err := time.Parse(layout, text); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
