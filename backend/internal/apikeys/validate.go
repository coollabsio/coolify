package apikeys

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/pem"
	"regexp"
	"slices"
	"strings"

	"app/internal/phpvalue"
)

const (
	invalidKey     = "The private key is invalid. Paste an unencrypted private key, not a public key or a certificate."
	otherFormat    = `PuTTY and other key formats are not supported. Paste the key in OpenSSH or PEM format. It starts with "-----BEGIN".`
	unsupportedKey = "This key type is not supported. Use an Ed25519, ECDSA (nistp256, nistp384, or nistp521), or RSA key."
)

// Format is formatPrivateKey().
func Format(private string) string { return phpvalue.Trim(private) + "\n" }

// phpseclib removes the first line of an OpenSSH key only when the line starts with "-".
var indentedOpenSSH = regexp.MustCompile(`(?m)^[^-\r\n][^\r\n]*BEGIN OPENSSH PRIVATE KEY`)

// ValidationError is PrivateKey::validationError(). It is empty for a valid key.
func ValidationError(private string) string {
	d := inspect(private)
	quantum := strings.HasPrefix(d.public, mldsa)
	switch {
	case quantum:
		return ""
	case !strings.HasPrefix(phpvalue.Trim(private), "-----BEGIN "):
		if isOtherFormat(private) {
			return otherFormat
		}
		return invalidKey
	case indentedOpenSSH.MatchString(private):
		return invalidKey
	case d.kind == nil && hasUnsupportedCurve(private):
		return unsupportedKey
	case d.kind == nil:
		return invalidKey
	case *d.kind == "dsa":
		return "DSA keys are not supported. Use an Ed25519 or RSA key."
	case *d.kind == "rsa" && *d.bits < 2048:
		return "RSA keys must have at least 2048 bits."
	}
	return ""
}

// Fingerprint is PrivateKey::generateFingerprint(). It is empty for a key that cannot be read.
func Fingerprint(private string) string {
	d := inspect(private)
	if d.kind == nil {
		return ""
	}
	return BodyFingerprint(d.public)
}

// Body is PrivateKey::publicKeyBody(): the key type and the key data.
func Body(private string) (string, bool) {
	d := inspect(private)
	return strings.TrimSpace(d.public), d.kind != nil
}

// BodyFingerprint is AuthorizedKeys::fingerprint() for "type base64" text.
func BodyFingerprint(public string) string {
	fields := strings.Fields(public)
	if len(fields) < 2 {
		return ""
	}
	blob, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(blob)
	return base64.RawStdEncoding.EncodeToString(sum[:])
}

var puttyEncryption = regexp.MustCompile(`\APuTTY-User-Key-File-[23]: [^\r\n]+\r?\nEncryption: none\r?\n`)

// isOtherFormat finds keys that phpseclib loads although Coolify does not
// accept their format: PuTTY files, and DER data with or without base64.
func isOtherFormat(private string) bool {
	raw := []byte(private) // The last byte of DER data can look like a space.
	private = phpvalue.Trim(private)
	if puttyEncryption.MatchString(private) {
		return strings.Contains(private, "Private-Lines:") && strings.Contains(private, "Private-MAC:")
	}
	if decoded, err := base64.StdEncoding.DecodeString(private); err == nil {
		raw = decoded
	}
	return isPrivateDER(raw)
}

func isPrivateDER(raw []byte) bool {
	if _, err := x509.ParsePKCS1PrivateKey(raw); err == nil {
		return true
	}
	if _, err := x509.ParsePKCS8PrivateKey(raw); err == nil {
		return true
	}
	_, err := x509.ParseECPrivateKey(raw)
	return err == nil
}

// The curves that phpseclib reads and OpenSSH has no key type for.
var unsupportedCurves = []asn1.ObjectIdentifier{
	{1, 3, 132, 0, 10}, {1, 3, 132, 0, 33}, {1, 3, 132, 0, 32}, {1, 3, 132, 0, 31}, {1, 2, 840, 10045, 3, 1, 1},
	{1, 3, 36, 3, 3, 2, 8, 1, 1, 7}, {1, 3, 36, 3, 3, 2, 8, 1, 1, 11}, {1, 3, 36, 3, 3, 2, 8, 1, 1, 13},
}

var (
	ecKey      = asn1.ObjectIdentifier{1, 2, 840, 10045, 2, 1}
	ed448Key   = asn1.ObjectIdentifier{1, 3, 101, 113}
	pemPrivate = regexp.MustCompile(`-----BEGIN (EC )?PRIVATE KEY-----`)
)

func hasUnsupportedCurve(private string) bool {
	if !pemPrivate.MatchString(private) {
		return false
	}
	block, _ := pem.Decode(bytes.TrimSpace([]byte(private)))
	if block == nil {
		return false
	}
	var pkcs8 struct {
		Version   int
		Algorithm struct {
			ID         asn1.ObjectIdentifier
			Parameters asn1.RawValue `asn1:"optional"`
		}
		Key []byte
	}
	var sec1 struct {
		Version int
		Key     []byte
		Curve   asn1.ObjectIdentifier `asn1:"optional,explicit,tag:0"`
		Public  asn1.BitString        `asn1:"optional,explicit,tag:1"`
	}
	var curve asn1.ObjectIdentifier
	if block.Type == "EC PRIVATE KEY" {
		if _, err := asn1.Unmarshal(block.Bytes, &sec1); err != nil {
			return false
		}
		curve = sec1.Curve
	} else {
		if _, err := asn1.Unmarshal(block.Bytes, &pkcs8); err != nil {
			return false
		}
		if pkcs8.Algorithm.ID.Equal(ed448Key) {
			return true
		}
		if !pkcs8.Algorithm.ID.Equal(ecKey) {
			return false
		}
		if _, err := asn1.Unmarshal(pkcs8.Algorithm.Parameters.FullBytes, &curve); err != nil {
			return false
		}
	}
	return slices.ContainsFunc(unsupportedCurves, curve.Equal)
}
