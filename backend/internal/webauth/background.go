package webauth

import (
	"fmt"
	"runtime/debug"
)

// Background runs work that goes on after the answer. A panic there would end the whole program, because the server catches only
// the panics of a request.
func Background(what string, work func()) {
	go func() {
		defer func() {
			if value := recover(); value != nil {
				logError(what, fmt.Errorf("panic: %v\n%s", value, debug.Stack()))
			}
		}()
		work()
	}()
}
