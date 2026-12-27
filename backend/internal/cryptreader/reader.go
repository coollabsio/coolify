// Package cryptreader reads Laravel encrypted columns after authorization.
package cryptreader

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"go.laravel.com/crypt"
)

var errUnreadable = errors.New("cannot read encrypted value")

// PreviousKeys returns the comma-separated APP_PREVIOUS_KEYS in rotation order.
func PreviousKeys() (previous []string) {
	// Match Laravel's empty-entry filtering without modifying raw keys.
	for key := range strings.SplitSeq(os.Getenv("APP_PREVIOUS_KEYS"), ",") {
		if key != "" {
			previous = append(previous, key)
		}
	}
	return previous
}

// New uses the current key and the previous keys.
func New() (*crypt.Encrypter, error) {
	e, err := crypt.New(os.Getenv("APP_KEY"), crypt.AES256CBC, PreviousKeys()...)
	if err != nil {
		return nil, errors.New("invalid application encryption configuration")
	}
	return e, nil
}

// String reads Eloquent encrypted casts and Laravel encryptString values.
func String(e *crypt.Encrypter, value string) (string, error) {
	if e == nil {
		return "", errUnreadable
	}
	text, err := e.DecryptString(value)
	if err != nil {
		return "", errUnreadable
	}
	return text, nil
}

// SerializedString accepts only a single string from Laravel encrypt().
// PHP counts bytes and permits embedded quotes, delimiters and NULs.
func SerializedString(e *crypt.Encrypter, value string) (string, error) {
	text, err := String(e, value)
	if err != nil {
		return "", err
	}
	header, body, found := strings.Cut(text, `:"`)
	body, terminated := strings.CutSuffix(body, `";`)
	if !found || !terminated || header != "s:"+strconv.Itoa(len(body)) {
		return "", errUnreadable
	}
	return body, nil
}
