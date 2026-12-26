// Package apitokens makes the random secrets of API tokens and Git sources.
package apitokens

import (
	"crypto/rand"
	"fmt"
	"hash/crc32"
)

// NewSecret is PersonalAccessToken::generateSecret().
func NewSecret() string {
	entropy := RandomToken(40)
	return fmt.Sprintf("%s%08x", entropy, crc32.ChecksumIEEE([]byte(entropy)))
}

// RandomToken is Str::random().
func RandomToken(length int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	out := make([]byte, 0, length)
	for len(out) < length {
		var chunk [64]byte
		_, _ = rand.Read(chunk[:]) // It never fails.
		for _, b := range chunk {
			// A larger byte would make the first letters more likely.
			if int(b) < 256-256%len(letters) && len(out) < length {
				out = append(out, letters[int(b)%len(letters)])
			}
		}
	}
	return string(out)
}
