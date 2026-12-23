package compose

import "fmt"

// Error is an exception that PHP throws for the same input. Class is the
// class name without its namespace.
type Error struct {
	Class   string
	Message string
}

func (e *Error) Error() string { return e.Message }

// fail stops the parser. recoverError turns it into an error at the exported functions.
func fail(format string, args ...any) {
	panic(&Error{Class: "Exception", Message: fmt.Sprintf(format, args...)})
}

func failAs(class, message string) {
	panic(&Error{Class: class, Message: message})
}

func recoverError(target *error) {
	switch failure := recover().(type) {
	case nil:
	case *Error:
		*target = failure
	default:
		panic(failure)
	}
}

// try runs f and returns the exception that it throws.
func try(f func()) (failure *Error) {
	defer func() {
		switch caught := recover().(type) {
		case nil:
		case *Error:
			failure = caught
		default:
			panic(caught)
		}
	}()
	f()
	return nil
}
