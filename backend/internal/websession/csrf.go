package websession

import (
	"crypto/subtle"
	"net/http"

	"go.laravel.com/crypt"
)

// Verified checks the CSRF token of a request that changes data: the _token input, the X-CSRF-TOKEN header or the
// encrypted X-XSRF-TOKEN header, in this order.
func (s *Session) Verified(r *http.Request, input Input, e *crypt.Encrypter) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	token := s.Token()
	if token == "" {
		return false
	}
	var given string
	if value, present := input["_token"]; present && value != nil {
		text, ok := value.(string)
		if !ok {
			return false
		}
		given = text
	}
	if given == "" || given == "0" {
		given = r.Header.Get("X-CSRF-TOKEN")
	}
	if given == "" || given == "0" {
		text, err := e.DecryptString(r.Header.Get("X-XSRF-TOKEN"))
		// The value has the 41-byte prefix of the cookie.
		if err != nil || len(text) < 41 {
			return false
		}
		given = text[41:]
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(given)) == 1
}
