package apiwrite

import (
	"strconv"
	"strings"
	"time"
)

var (
	cronMonths   = strings.Fields("jan feb mar apr may jun jul aug sep oct nov dec")
	cronWeekdays = strings.Fields("sun mon tue wed thu fri sat")
	cronMinimum  = [5]int64{0, 0, 1, 1, 0}
	cronMaximum  = [5]int64{59, 23, 31, 12, 7}
)

// ValidateCron is validate_cron_expression(). It has the rules of the library
// Poliander\Cron, which differ from the library that runs the schedules.
func ValidateCron(expression string) bool {
	if !Bool(expression) {
		return false
	}
	if _, ok := cronNames[expression]; ok {
		return true
	}
	segments := strings.FieldsFunc(expression, func(r rune) bool { return strings.ContainsRune(" \t\n\r\f\v", r) })
	// trim() keeps a form feed, which then makes an empty first or last segment.
	if len(segments) != 5 || strings.HasPrefix(strings.Trim(expression, " \t\n\r\x00\v"), "\f") || strings.HasSuffix(strings.Trim(expression, " \t\n\r\x00\v"), "\f") {
		return false
	}
	var registers [5]map[int64]bool
	for i, segment := range segments {
		registers[i] = map[int64]bool{}
		if !cronSegment(registers[i], i, segment) {
			return false
		}
	}
	if registers[4][7] {
		registers[4][0] = true
	}
	// A date must exist in the next 27 years.
	year := time.Now().Year()
	for y := year; y < year+27; y++ {
		for month := range registers[3] {
			for day := range registers[2] {
				date := time.Date(y, time.Month(month), int(day), 0, 0, 0, 0, time.UTC)
				if date.Day() == int(day) && registers[4][int64(date.Weekday())] {
					return true
				}
			}
		}
	}
	return false
}

func cronSegment(register map[int64]bool, position int, segment string) bool {
	// A name stands alone: names in lists and ranges are invalid.
	for i, name := range map[int][]string{3: cronMonths, 4: cronWeekdays}[position] {
		if strings.EqualFold(segment, name) {
			register[int64(i)+cronMinimum[position]] = true
			return true
		}
	}
	for element := range strings.SplitSeq(segment, ",") {
		step := int64(1)
		if value, stepping, ok := strings.Cut(element, "/"); ok {
			if step = Int(stepping); strings.Contains(stepping, "/") || step < 1 || step > cronMaximum[position] {
				return false
			}
			element = value
		}
		if n, ok := cronValue(element, position); ok {
			if step != 1 {
				return false
			}
			register[n] = true
			continue
		}
		low, high := cronMinimum[position], cronMaximum[position]
		if element != "*" {
			from, to, _ := strings.Cut(element, "-")
			var valid [2]bool
			low, valid[0] = cronValue(from, position)
			high, valid[1] = cronValue(to, position)
			if !valid[0] || !valid[1] || low > high {
				return false
			}
		}
		for n := low; n <= high; n += step {
			if position == 4 {
				register[n%7] = true
			} else {
				register[n] = true
			}
		}
	}
	return true
}

func cronValue(text string, position int) (int64, bool) {
	if text == "" || strings.Trim(text, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(text, 10, 64)
	return n, err == nil && n >= cronMinimum[position] && n <= cronMaximum[position]
}
