package places

import (
	"errors"
	"net/http"

	"app/internal/projectconfig"
	"app/internal/webauth"
	"app/internal/webshell"
)

func IsMissing(err error) bool {
	abort, ok := err.(*webauth.Abort)
	return ok && abort.Status == http.StatusNotFound
}

// ErrorMessage is errorText() for PHP code that also shows the text of a missing record.
func ErrorMessage(c *webauth.Context, err error) (string, error) {
	var abort *webauth.Abort
	if errors.As(err, &abort) && abort.Status == http.StatusNotFound {
		return abort.Message, nil
	}
	if text, ok := projectconfig.Reason(err); ok {
		return text, nil
	}
	return webshell.ErrorText(c, err)
}
