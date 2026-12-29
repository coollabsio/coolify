package apiwrite

import (
	"io"
	"net/http"
)

// AllowLargeBody reads the request body with another limit than the other routes. Call it before Body.
func (c *Call) AllowLargeBody(limit int64) error {
	raw, err := io.ReadAll(http.MaxBytesReader(c.w, c.R.Body, limit))
	if err == nil {
		c.body = raw
	}
	return err
}
