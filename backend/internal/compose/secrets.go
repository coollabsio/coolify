package compose

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"time"

	"app/internal/phpvalue"
)

// Generator makes the random values of a parse.
type Generator interface {
	// Secret returns the value for a command such as PASSWORD_64. The names let a caller return a known value.
	Secret(variable, command string) string
	PublicID(name string) string
}

// RandomGenerator reads crypto/rand.
type RandomGenerator struct{}

const (
	letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	digits  = "0123456789"
	symbols = `~!#$%^&*()-_.,<>?/\{}[]|:;`
)

// secretSizes are the lengths in characters. For REALBASE64 and HEX they are bytes.
var secretSizes = map[string]int{
	"PASSWORD": 32, "PASSWORD_64": 64, "PASSWORDWITHSYMBOLS": 32, "PASSWORDWITHSYMBOLS_64": 64,
	"BASE64": 32, "BASE64_32": 32, "BASE64_64": 64, "BASE64_128": 128,
	"REALBASE64": 32, "REALBASE64_32": 32, "REALBASE64_64": 64, "REALBASE64_128": 128,
	"HEX_32": 16, "HEX_64": 32, "HEX_128": 64,
	"USER": 16, "LOWERCASEUSER": 16,
}

var tokenCommands = []string{"SUPABASEANON", "SUPABASESERVICE"}

func (RandomGenerator) PublicID(_ string) string {
	return phpvalue.ASCIILower(randomText(24, letters+digits))
}

func (RandomGenerator) Secret(_, command string) string {
	size := secretSizes[command]
	switch command {
	case "PASSWORD", "PASSWORD_64":
		return randomPassword(size, letters, digits)
	case "PASSWORDWITHSYMBOLS", "PASSWORDWITHSYMBOLS_64":
		return randomPassword(size, letters, digits, symbols)
	case "REALBASE64", "REALBASE64_32", "REALBASE64_64", "REALBASE64_128":
		return base64.StdEncoding.EncodeToString(randomBytes(size))
	case "HEX_32", "HEX_64", "HEX_128":
		return hex.EncodeToString(randomBytes(size))
	case "LOWERCASEUSER":
		return phpvalue.ASCIILower(randomText(size, letters+digits))
	}
	return randomText(size, letters+digits)
}

func randomBytes(size int) []byte {
	b := make([]byte, size)
	_, _ = rand.Read(b) // never fails since Go 1.24
	return b
}

func randomIndex(size int) int {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(size)))
	if err != nil {
		panic(err)
	}
	return int(n.Int64())
}

func randomText(size int, alphabet string) string {
	b := make([]byte, size)
	for i := range b {
		b[i] = alphabet[randomIndex(len(alphabet))]
	}
	return string(b)
}

// randomPassword uses at least one character of each alphabet.
func randomPassword(size int, alphabets ...string) string {
	var all string
	for _, alphabet := range alphabets {
		all += alphabet
	}
	b := []byte(randomText(size, all))
	for i, alphabet := range alphabets {
		b[i] = alphabet[randomIndex(len(alphabet))]
	}
	for i := len(b) - 1; i > 0; i-- {
		j := randomIndex(i + 1)
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

// secret is generateEnvValue(). It returns nil for an unknown command.
func (p *parser) secret(variable, command string, preview bool) *string {
	switch command {
	case "SUPABASEANON":
		return p.supabaseToken("anon", preview)
	case "SUPABASESERVICE":
		return p.supabaseToken("service_role", preview)
	}
	if secretSizes[command] == 0 {
		return nil
	}
	return ptr(p.Generator.Secret(variable, command))
}

// Generate is generateEnvValue() for a variable of the service. It returns nil for an unknown command.
func (s *Service) Generate(variable, command string) (value *string, err error) {
	defer recoverError(&err)
	return newServiceParser(s).secret(variable, command, false), nil
}

// supabaseToken signs a JWT for 100 years with SERVICE_PASSWORD_JWT.
func (p *parser) supabaseToken(role string, preview bool) *string {
	variable := p.variable("SERVICE_PASSWORD_JWT", preview)
	if variable == nil {
		return nil
	}
	key := phpvalue.OrEmpty(variable.Value)
	if key == "" {
		failAs("InvalidKeyProvided", "Key cannot be empty")
	}
	if len(key) < sha256.Size {
		failAs("InvalidKeyProvided", fmt.Sprintf("Key provided is shorter than 256 bits, only %d bits provided", len(key)*8))
	}
	issued := p.Now.Truncate(time.Minute)
	claims := fmt.Sprintf(`{"iss":"supabase","iat":%d,"exp":%d,"role":"%s"}`, issued.Unix(), issued.AddDate(100, 0, 0).Unix(), role)
	token := base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"HS256"}`)) + "." + base64.RawURLEncoding.EncodeToString([]byte(claims))
	signature := hmac.New(sha256.New, []byte(key))
	signature.Write([]byte(token))
	return ptr(token + "." + base64.RawURLEncoding.EncodeToString(signature.Sum(nil)))
}
