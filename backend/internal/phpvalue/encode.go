package phpvalue

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"strings"
)

// Base64 is base64_encode().
func Base64(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }

// RawURLEncode is rawurlencode().
func RawURLEncode(text string) string {
	return strings.ReplaceAll(url.QueryEscape(text), "+", "%20")
}

// MD5 is md5().
func MD5(text string) string {
	sum := md5.Sum([]byte(text))
	return hex.EncodeToString(sum[:])
}

// SHA256 is hash('sha256', $text).
func SHA256(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
