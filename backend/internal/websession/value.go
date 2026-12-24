package websession

import "app/internal/phpserialize"

// Value is one entry of a session. The payload can hold objects of PHP, which stay as PHP wrote them.
type Value = phpserialize.Value

// List returns an array value.
func List(v ...*Value) *Value { return phpserialize.List(v...) }
