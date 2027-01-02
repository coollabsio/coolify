package application

import "app/internal/apiwrite"

// Changed is isChanged().
func (c Change) Changed() bool { return len(c.changes) > 0 }

// BuildReasons is buildReasons(): why the next deployment must build the image.
func (c Change) BuildReasons() []any { return c.buildReasons() }

// Map is toArray(). The entries of "changes" are maps too.
func (c Change) Map() *apiwrite.Map { return c.toArray() }
