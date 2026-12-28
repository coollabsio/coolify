package metrics

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type window struct {
	minutes int
	to      time.Time // The zero time is now.
	types   []string
}

// Like the PHP query parser, use the last scalar value and reject arrays.
func query(q url.Values, key, def string) (string, bool) {
	for k := range q {
		if strings.HasPrefix(k, key+"[") {
			return "", true
		}
	}
	if v := q[key]; len(v) > 0 {
		return strings.TrimSpace(v[len(v)-1]), true
	}
	return def, false
}

func parseDate(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.DateTime, time.DateOnly, "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// Match ValidatesMetricsWindow for minutes or ISO date windows. Apply retention
// after validating the whole query so invalid type errors are preserved.
func parseWindow(q url.Values, days int, server bool, now time.Time) (window, map[string][]string) {
	var result window
	failures := map[string][]string{}
	fail := func(key, msg string) { failures[key] = append(failures[key], msg) }
	minutes, hasMinutes := query(q, "minutes", "10")
	from, hasFrom := query(q, "from", "")
	to, hasTo := query(q, "to", "")
	n, err := strconv.Atoi(minutes)
	if err != nil || (strconv.Itoa(n) != strings.TrimPrefix(minutes, "+") && minutes != "-0") {
		fail("minutes", "The minutes field must be an integer.")
	}
	if value, e := strconv.ParseFloat(minutes, 64); (e == nil && value < 1) || (minutes == "" && q.Has("minutes")) {
		fail("minutes", "The minutes field must be at least 1.")
	}
	if hasMinutes && minutes != "" && (from != "" || to != "") {
		fail("minutes", "The minutes field prohibits from / to from being present.")
	}
	start, validFrom := parseDate(from)
	end, validTo := parseDate(to)
	if hasFrom && !validFrom {
		fail("from", "The from field must be a valid date.")
		if from == "" && to != "" {
			fail("from", "The from field is required when to is present.")
		}
	}
	if hasTo {
		if !validTo {
			fail("to", "The to field must be a valid date.")
		}
		if !validTo || validFrom && !end.After(start) {
			fail("to", "The to field must be a date after from.")
		}
	}
	result.types = []string{"cpu", "memory"}
	if server {
		types, _ := query(q, "types", "cpu,memory")
		if types == "" {
			fail("types", "The types field must be a string.")
		} else {
			result.types = strings.Split(types, ",")
			var unknown []string
			for _, kind := range result.types {
				switch kind {
				case "cpu", "memory", "disk", "network", "load":
				default:
					unknown = append(unknown, kind)
				}
			}
			if len(unknown) > 0 {
				fail("types", "Unknown metric types: "+strings.Join(unknown, ", ")+". Use cpu, memory, disk, network, or load.")
			}
		}
	}
	if len(failures) > 0 {
		return result, failures
	}
	retention := fmt.Sprintf("The requested metrics history exceeds the configured Sentinel retention period of %d day(s).", days)
	if !hasFrom {
		if n > days*1440 {
			fail("minutes", retention)
		}
		result.minutes = n
	} else {
		if !validTo || end.After(now) {
			end = now
		} else {
			result.to = end
		}
		if start.Before(now.AddDate(0, 0, -days)) {
			fail("from", retention)
		} else if !start.Before(now) {
			fail("from", "The from field must be a date before now.")
		}
		result.minutes = max(1, int(math.Ceil(end.Sub(start).Minutes())))
	}
	return result, failures
}
