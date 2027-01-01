package apiwrite

import (
	"io"
	"net/http"

	"app/internal/memorybudget"
)

// AllowLargeBody reads the request body with another limit than the other routes. Call it before Body. A body that needs more
// than the shared memory limit is allowed while no other large request runs, so its values are not counted.
func (c *Call) AllowLargeBody(limit int64, tooLarge string) error {
	if err := c.reserveBody(limit, memorybudget.Limit); err != nil {
		return err
	}
	c.memory.counted = true
	raw, err := io.ReadAll(http.MaxBytesReader(c.w, c.R.Body, limit))
	if err != nil {
		return FailMessage(http.StatusRequestEntityTooLarge, tooLarge)
	}
	c.body = raw
	return nil
}
