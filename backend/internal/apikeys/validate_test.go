package apikeys

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"testing"
)

// PHP reads a DER key also when its last byte looks like a space, and says that the format is not supported.
func TestDERKeyThatEndsWithASpaceHasAnotherFormat(t *testing.T) {
	for {
		key, err := rsa.GenerateKey(rand.Reader, 1024)
		if err != nil {
			t.Fatal(err)
		}
		if der := x509.MarshalPKCS1PrivateKey(key); der[len(der)-1] == ' ' {
			if message := ValidationError(string(der)); message != otherFormat {
				t.Errorf("got %q", message)
			}
			return
		}
	}
}
