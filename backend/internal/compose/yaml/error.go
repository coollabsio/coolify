package yaml

import (
	"fmt"
	"strings"
)

// ParseError has the message of Symfony's ParseException.
type ParseError struct {
	raw     string
	line    int
	snippet string
}

func (e *ParseError) Error() string {
	message, dot := strings.CutSuffix(e.raw, ".")
	if e.line >= 0 {
		message += fmt.Sprintf(" at line %d", e.line)
	}
	if e.snippet != "" && e.snippet != "0" {
		message += fmt.Sprintf(" (near \"%s\")", e.snippet)
	}
	if dot {
		message += "."
	}
	return message
}

func fail(line int, snippet, format string, args ...any) {
	panic(&ParseError{raw: fmt.Sprintf(format, args...), line: line, snippet: snippet})
}

// attempt returns the parse error that run raises.
func attempt(run func()) (err *ParseError) {
	defer func() {
		if r := recover(); r != nil {
			parseError, ok := r.(*ParseError)
			if !ok {
				panic(r)
			}
			err = parseError
		}
	}()
	run()
	return nil
}
