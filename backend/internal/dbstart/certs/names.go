package certs

import (
	"net/netip"
	"strings"
)

// ValidCommonName is SslHelper::isValidCommonName().
func ValidCommonName(name any) bool {
	text, ok := name.(string)
	return ok && validCommonName.MatchString(text)
}

// ValidAlternativeName is SslHelper::isValidSubjectAlternativeName(): "DNS:<name>" or "IP:<address>".
func ValidAlternativeName(name any) bool {
	text, _ := name.(string)
	kind, value, _ := strings.Cut(text, ":")
	switch kind {
	case "DNS":
		return validDNSName.MatchString(value)
	case "IP":
		address, err := netip.ParseAddr(value)
		return err == nil && address.Zone() == ""
	}
	return false
}

// IsFilePath is SslHelper::isFilePath(): PHP's OpenSSL functions would read this file instead of parsing the text.
func IsFilePath(pem any) bool {
	text, _ := pem.(string)
	return strings.HasPrefix(text, "file://")
}
