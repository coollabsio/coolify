// Package schedule decides when a schedule is due and records its occurrences,
// like Cron\CronExpression and App\Services\ScheduledJobDeliveryService.
package schedule

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// presets is VALID_CRON_STRINGS and the aliases of Cron\CronExpression.
var presets = map[string]string{
	"every_minute": "* * * * *", "hourly": "0 * * * *", "daily": "0 0 * * *", "weekly": "0 0 * * 0", "monthly": "0 0 1 * *", "yearly": "0 0 1 1 *",
}

var aliases = map[string]string{
	"@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *", "@monthly": "0 0 1 * *", "@weekly": "0 0 * * 0",
	"@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@hourly": "0 * * * *",
}

const (
	minute = iota
	hour
	day
	month
	weekday
)

var (
	months   = []string{"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}
	weekdays = []string{"MON", "TUE", "WED", "THU", "FRI", "SAT", "SUN"}
	lowest   = [5]int{0, 0, 1, 1, 0}
	highest  = [5]int{59, 23, 31, 12, 7}
	number   = regexp.MustCompile(`^\+?\d+$`)
	step     = regexp.MustCompile(`^\+?[1-9]\d*$`)
	hours    = regexp.MustCompile(`^[\d,\-]+$`)
)

// Expression is a parsed cron expression with the rules of Cron\CronExpression,
// which differ from other cron parsers in the details.
type Expression struct{ fields [5]string }

// Parse accepts a cron expression, an alias such as @daily, or a preset such as daily.
func Parse(text string) (Expression, error) {
	if preset, ok := presets[text]; ok {
		text = preset
	}
	if alias, ok := aliases[strings.ToLower(text)]; ok {
		text = alias
	}
	invalid := fmt.Errorf("%s is not a valid CRON expression", text)
	parts := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\n\r\f\v", r) })
	if len(parts) != 5 || parts[minute] == "?" || parts[hour] == "?" || parts[month] == "?" || parts[day] == "?" && parts[weekday] == "?" {
		return Expression{}, invalid
	}
	e := Expression{[5]string(parts)}
	for position, part := range e.fields {
		if !valid(position, part) {
			return Expression{}, fmt.Errorf("Invalid CRON field value %s at position %d", part, position)
		}
	}
	return e, nil
}

// Repeats is cronRepeatsLocalTime(): the clock has the same local times twice when daylight saving time ends, and a schedule
// with fixed hours, for example 30 2 * * *, runs once for each of them. The zone is the one of due.
func (e Expression) Repeats(last, due time.Time) bool {
	const layout = "2006-01-02 15:04"
	return hours.MatchString(e.fields[hour]) && last.In(due.Location()).Format(layout) >= due.Format(layout)
}

func literal(position int, value string) string {
	names := map[int][]string{month: months, weekday: weekdays}[position]
	if i := slices.Index(names, strings.ToUpper(value)); i >= 0 {
		return strconv.Itoa(i + 1)
	}
	return value
}

func valid(position int, value string) bool {
	switch {
	case basic(position, value):
		return position != day || !strings.Contains(value, ",") || !strings.ContainsAny(value, "WL")
	case position == day && !strings.Contains(value, ","):
		rest, nearest := strings.CutSuffix(value, "W")
		return value == "?" || value == "L" || nearest && valid(position, rest)
	case position == weekday:
		if value == "?" {
			return true
		}
		if name, nth, ok := strings.Cut(value, "#"); ok && basic(position, literal(position, name)) && len(nth) == 1 && nth >= "1" && nth <= "5" {
			return true
		}
		rest, last := strings.CutSuffix(value, "L")
		return last && valid(position, rest)
	}
	return false
}

func basic(position int, value string) bool {
	value = literal(position, value)
	if value == "*" {
		return true
	}
	if strings.Contains(value, ",") {
		for item := range strings.SplitSeq(value, ",") {
			// A list item can use the extras of its field, for example 1#2,3L.
			if !valid(position, item) {
				return false
			}
		}
		return true
	}
	if span, every, ok := strings.Cut(value, "/"); ok {
		return !number.MatchString(span) && step.MatchString(every) && valid(position, span)
	}
	if from, to, ok := strings.Cut(value, "-"); ok {
		from, to = literal(position, from), literal(position, to)
		return from != "*" && to != "*" && valid(position, from) && valid(position, to)
	}
	if !number.MatchString(value) {
		return false
	}
	n := integer(value)
	return n >= lowest[position] && n <= highest[position]
}

// integer is (int) $value.
func integer(value string) int {
	end := 0
	for end < len(value) && (value[end] >= '0' && value[end] <= '9' || end == 0 && strings.ContainsRune("+-", rune(value[0]))) {
		end++
	}
	n, _ := strconv.Atoi(value[:end])
	return n
}

// matches is AbstractField::isSatisfied().
func matches(position, n int, value string) bool {
	if span, every, ok := strings.Cut(value, "/"); ok {
		size := integer(every)
		if size == 0 {
			return false
		}
		from, to := lowest[position], highest[position]
		if span != "*" {
			first, last, ranged := strings.Cut(span, "-")
			from = integer(first)
			if to = from; ranged {
				to = integer(last)
			}
			if from < lowest[position] || from > to || to > highest[position] {
				return false // PHP throws, so the schedule never runs.
			}
		}
		if count := highest[position] - lowest[position] + 1; size > highest[position] {
			return n == lowest[position]+size%count
		}
		return n >= from && n <= to && (n-from)%size == 0
	}
	if from, to, ok := strings.Cut(value, "-"); ok {
		return n >= integer(literal(position, from)) && n <= integer(literal(position, to))
	}
	return value == "*" || n == integer(value)
}

func (e Expression) satisfied(position int, at time.Time, backwards bool) bool {
	for item := range strings.SplitSeq(e.fields[position], ",") {
		if satisfied(position, item, at, backwards) {
			return true
		}
	}
	return false
}

func satisfied(position int, value string, at time.Time, backwards bool) bool {
	if value == "*" || value == "?" {
		return true
	}
	switch position {
	case minute:
		return matches(position, at.Minute(), value)
	case hour:
		return matches(position, at.Hour(), value) || shifted(value, at, backwards)
	case month:
		return matches(position, int(at.Month()), literal(position, value))
	case day:
		return onDay(value, at)
	}
	return onWeekday(value, at)
}

// shifted runs the hour that a clock change skips, in the hour after the change.
func shifted(value string, at time.Time, backwards bool) bool {
	start, _ := at.ZoneBounds()
	if start.IsZero() || start.Unix() <= at.Unix()-3600 {
		return false
	}
	_, last := at.Add(-time.Hour).Zone()
	_, next := at.Add(time.Hour).Zone()
	if next-last >= 3600 {
		return matches(hour, at.Hour()-1, value)
	}
	return !backwards && next-last <= -3600 && matches(hour, at.Hour()+1, value)
}

func daysIn(at time.Time) int {
	return time.Date(at.Year(), at.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func onDay(value string, at time.Time) bool {
	if value == "L" {
		return at.Day() == daysIn(at)
	}
	target, nearest := strings.CutSuffix(value, "W")
	if !nearest {
		return matches(day, at.Day(), value)
	}
	for _, shift := range []int{0, -1, 1, -2, 2} {
		candidate := time.Date(at.Year(), at.Month(), integer(target)+shift, 0, 0, 0, 0, time.UTC)
		if d := candidate.Weekday(); d == time.Saturday || d == time.Sunday || shift != 0 && candidate.Month() != at.Month() {
			continue
		}
		return candidate.Day() == at.Day()
	}
	return false
}

func onWeekday(value string, at time.Time) bool {
	value = literal(weekday, value)
	current := int(at.Weekday())
	if i := strings.Index(value, "L"); i > 0 {
		return integer(literal(weekday, value[:i]))%7 == current && daysIn(at)-at.Day() < 7
	}
	if name, nth, ok := strings.Cut(value, "#"); ok {
		return integer(literal(weekday, name))%7 == current && (at.Day()-1)/7+1 == integer(nth)
	}
	if from, to, ok := strings.Cut(value, "-"); ok {
		if from == "7" {
			from = "0"
		} else if to == "0" {
			to = "7"
		}
		value = from + "-" + to
	}
	// Sunday is 0 or 7. PHP uses 7 when the expression has the digit 7.
	if current == 0 && strings.Contains(value, "7") {
		current = 7
	}
	return matches(weekday, current, value)
}

func (e Expression) at(t time.Time, backwards bool) bool {
	return e.satisfied(minute, t, backwards) && e.satisfied(hour, t, backwards) &&
		e.satisfied(month, t, backwards) && e.matchesDay(t, backwards)
}

func (e Expression) matchesDay(t time.Time, backwards bool) bool {
	// With both day fields, one of them is enough.
	d, w := e.fields[day], e.fields[weekday]
	if d != "*" && d != "?" && w != "*" && w != "?" {
		return e.satisfied(day, t, backwards) || e.satisfied(weekday, t, backwards)
	}
	return e.satisfied(day, t, backwards) && e.satisfied(weekday, t, backwards)
}

func startOfMinute(t time.Time) time.Time {
	return t.Add(-time.Duration(t.Second())*time.Second - time.Duration(t.Nanosecond()))
}

// Due is isDue(): the expression matches the minute of t in the zone of t.
func (e Expression) Due(t time.Time) bool { return e.at(startOfMinute(t), false) }

// Previous is the newest run at or before t, in the zone of t. It is the zero
// time when that run is older than the window.
func (e Expression) Previous(t time.Time, window time.Duration) time.Time {
	limit := t.Add(-window)
	for at := startOfMinute(t); !at.Before(limit); {
		start, _ := at.ZoneBounds()
		h, m, _ := at.Clock()
		skip := 0
		switch {
		case !e.satisfied(month, at, true):
			skip = ((at.Day()-1)*24+h)*60 + m
		case !e.matchesDay(at, true):
			skip = h*60 + m
		case !e.satisfied(hour, at, true):
			// shifted can change the result during the first hour after a clock change.
			if start.IsZero() || at.Sub(start) >= time.Hour+time.Duration(m)*time.Minute {
				skip = m
			}
		case e.satisfied(minute, at, true):
			return at
		}
		// Count whole minutes in this zone interval. The first minute before
		// the change can have a different local date or hour.
		if !start.IsZero() {
			skip = min(skip, int(at.Sub(start)/time.Minute))
		}
		at = at.Add(-time.Duration(skip+1) * time.Minute)
	}
	return time.Time{}
}

// Next is getNextRunDate(): the first run after t.
func (e Expression) Next(t time.Time) (time.Time, error) {
	at := startOfMinute(t).Add(time.Minute)
	for limit := t.AddDate(9, 0, 0); at.Before(limit); {
		if e.at(at, false) {
			return at, nil
		}
		// No run in this month, or no run in this hour: skip ahead.
		if !e.satisfied(month, at, false) {
			at = time.Date(at.Year(), at.Month()+1, 1, 0, 0, 0, 0, at.Location())
			continue
		}
		if at.Minute() == 0 && !e.satisfied(hour, at, false) && !e.satisfied(hour, at.Add(59*time.Minute), false) {
			at = at.Add(30 * time.Minute) // Some zones change their clock by half an hour.
			continue
		}
		at = at.Add(time.Minute)
	}
	return time.Time{}, errors.New("Impossible CRON expression")
}
