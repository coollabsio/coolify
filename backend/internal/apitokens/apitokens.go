// Package apitokens makes the random secrets of API tokens and Git sources.
package apitokens

import (
	"fmt"
	"hash/crc32"

	"go.laravel.com/str"
)

// NewSecret is PersonalAccessToken::generateSecret().
func NewSecret() string {
	entropy := str.Random(40)
	return fmt.Sprintf("%s%08x", entropy, crc32.ChecksumIEEE([]byte(entropy)))
}
