package sshkeys

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// PublicKey is PrivateKey::getPublicKey(). It returns the text "Error loading
// private key" for a key that cannot be read, as PHP does.
func PublicKey(private string) string { return Inspect(private).Public }

// MD5Fingerprint is PrivateKey::generateMd5Fingerprint(). It is empty for a key
// that cannot be read, and for a post-quantum key.
func MD5Fingerprint(private string) string {
	d := Inspect(private)
	if d.Kind == nil || strings.HasPrefix(d.Public, mldsa) {
		return ""
	}
	blob, err := base64.StdEncoding.DecodeString(strings.Fields(d.Public)[1])
	if err != nil {
		return ""
	}
	sum := md5.Sum(blob)
	pairs := make([]string, len(sum))
	for i, b := range sum {
		pairs[i] = hex.EncodeToString([]byte{b})
	}
	return strings.Join(pairs, ":")
}

// Weak tells whether SSH servers refuse the key or should not trust it: DSA, and RSA below 3072 bits. It is
// PrivateKey::isWeak().
func Weak(private string) bool { return Inspect(private).Weak }
