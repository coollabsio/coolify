package apiwrite

import (
	"slices"
	"strings"
	"sync"
	"time"
)

var timezones = sync.OnceValue(func() []string { return strings.Fields(timezoneText) })

// Timezone gives a time zone that validate_timezone() accepts, and nil for any other name.
func Timezone(name string) *time.Location {
	if !slices.Contains(timezones(), name) {
		return nil
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	return zone
}
