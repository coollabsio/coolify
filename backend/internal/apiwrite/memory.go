package apiwrite

import (
	"net/http"

	"app/internal/memorybudget"
	"app/internal/phpvalue"
)

// callMemory is the part of the shared memory limit that a Call holds until its reply.
type callMemory struct {
	reservation memorybudget.Reservation
	counted     bool  // The memory of the body and its values is reserved.
	err         error // The reply when other requests leave too little. It stays, because some readers of a body ignore its errors.
}

func (m *callMemory) keep(reserved bool) error {
	if !reserved {
		m.err = &failure{Response: Response{Status: http.StatusServiceUnavailable, Body: M("message", "Too many large requests. Try again later."),
			Header: http.Header{"Retry-After": {"30"}}}}
	}
	return m.err
}

// reserveBody reserves the body and its copy before it is read.
func (c *Call) reserveBody(limit, most int64) error {
	if c.memory.err != nil || c.memory.counted || memorybudget.IsCovered(c.R.Context()) {
		return c.memory.err
	}
	size := c.R.ContentLength
	if size < 0 || size > limit {
		size = limit
	}
	return c.memory.keep(c.memory.reservation.Add(min(2*size, most)))
}

// reserveValues reserves the values of the body before they are decoded.
func (c *Call) reserveValues() error {
	if c.memory.err != nil || c.memory.counted || memorybudget.IsCovered(c.R.Context()) {
		return c.memory.err
	}
	c.memory.counted = true
	return c.memory.keep(c.memory.reservation.AddValues(phpvalue.JSONSize(c.body)))
}
