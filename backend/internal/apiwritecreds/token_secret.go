package apiwritecreds

import (
	"fmt"
	"hash/crc32"
)

// NewTokenSecret is PersonalAccessToken::generateSecret().
func NewTokenSecret() string {
	entropy := randomToken(40)
	return fmt.Sprintf("%s%08x", entropy, crc32.ChecksumIEEE([]byte(entropy)))
}
