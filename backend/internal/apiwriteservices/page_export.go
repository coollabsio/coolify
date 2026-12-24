package apiwriteservices

import (
	"errors"

	"app/internal/apiwrite"
)

// EnsureAccepted is ensureDockerComposeAccepted() for a page.
func EnsureAccepted(c *apiwrite.Call, service *apiwrite.Record) error {
	return ensureAccepted(c, service)
}

// Rejected gives the message of Docker Compose that refused a file in EnsureAccepted.
func Rejected(err error) (string, bool) {
	var refused *composeRejected
	if errors.As(err, &refused) {
		return refused.message, true
	}
	return "", false
}
