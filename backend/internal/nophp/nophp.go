// Package nophp knows if this installation has no PHP. Next to PHP, as in the comparisons, Go gives back the work that it
// cannot do. Without PHP that is a defect: the program logs the reason and fails.
package nophp

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"sync/atomic"
)

// On reads COOLIFY_GO_ONLY, which is off by default.
func On() bool {
	on, err := strconv.ParseBool(os.Getenv("COOLIFY_GO_ONLY"))
	return err == nil && on
}

var refused atomic.Int64

// Refused logs work that only PHP can do on an installation without PHP, and returns the error for it.
func Refused(what, reason string) error {
	refused.Add(1)
	err := fmt.Errorf("%s needs PHP, and this installation has none: %s", what, reason)
	log.Print("no php: ", err)
	return err
}

// Count is the number of refusals since the start. Tests expect zero.
func Count() int64 { return refused.Load() }
