package nodelink

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"app/models"
	"go.laravel.com/crypt"
)

// CredentialLifetime is the time that Sentinel can use a credential to connect. Sentinel gets a new one before the end.
const CredentialLifetime = 15 * time.Minute

// Credential lets a Sentinel connect as the Node until the given time: "<uuid>.<unix time>.<token hash>.<signature>". Only Coolify
// reads it. It ends early when the Node gets another Sentinel token.
func Credential(key *crypt.Encrypter, node *models.Node, until time.Time) string {
	text := node.UUID + "." + strconv.FormatInt(until.Unix(), 10) + "." + tokenHash(key, node)
	return text + "." + sign(key.Keys()[0], text)
}

type claims struct{ node, tokenHash string }

func readCredential(key *crypt.Encrypter, credential string, now time.Time) (claims, bool) {
	if len(credential) > 1024 { // Before the work for each part, because the sender has no login yet.
		return claims{}, false
	}
	parts := strings.Split(credential, ".")
	if len(parts) != 4 {
		return claims{}, false
	}
	text := strings.Join(parts[:3], ".")
	signed := false
	for _, secret := range key.Keys() { // The previous keys too, for a restart with a new APP_KEY.
		signed = hmac.Equal([]byte(sign(secret, text)), []byte(parts[3])) || signed
	}
	until, err := strconv.ParseInt(parts[1], 10, 64)
	if !signed || err != nil || now.Unix() >= until {
		return claims{}, false
	}
	return claims{node: parts[0], tokenHash: parts[2]}, true
}

func sign(secret []byte, text string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("coolify node credential\n" + text))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// tokenHash is empty for a Node without a readable token, which cannot connect.
func tokenHash(key *crypt.Encrypter, node *models.Node) string {
	token := node.SentinelToken.Text(key)
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:16])
}
