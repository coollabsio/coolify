package apiwrite

import (
	"errors"
	"net/http"
)

// IsNotFound tells a 404 of Find from other errors, for a controller with its own message.
func IsNotFound(err error) bool {
	var f *failure
	return errors.As(err, &f) && f.Status == http.StatusNotFound
}
