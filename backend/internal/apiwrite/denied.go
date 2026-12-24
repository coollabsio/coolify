package apiwrite

import (
	"errors"
	"net/http"
)

// IsDenied tells a 403 of Authorize from other errors, for a controller that
// replies with its own message.
func IsDenied(err error) bool {
	var f *failure
	return errors.As(err, &f) && f.Status == http.StatusForbidden
}
