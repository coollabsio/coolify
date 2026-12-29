// Package contain turns a panic into an error. A panic in a goroutine of its own stops the whole process, so the
// goroutines that share the work of a request or a job run their part with Panic.
package contain

import "fmt"

func Panic(run func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return run()
}
