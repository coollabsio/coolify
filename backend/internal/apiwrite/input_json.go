package apiwrite

import "fmt"

// JSONFields is $request->json()->all() for an action without
// validateIncomingRequest(). A missing or invalid body gives no fields.
func (c *Call) JSONFields() Input {
	out := M()
	if body, err := c.json(); err == nil {
		out = fields(body)
	}
	for _, key := range out.Keys() {
		out.Set(key, clean(key, out.Get(key)))
	}
	return Input{out}
}

// Summary is the message of a ValidationException.
func (e *Errors) Summary() string {
	total := 0
	for _, key := range e.fields.Keys() {
		total += len(e.fields.Get(key).([]string))
	}
	text := e.First()
	switch {
	case total == 2:
		text += " (and 1 more error)"
	case total > 2:
		text += fmt.Sprintf(" (and %d more errors)", total-1)
	}
	return text
}
