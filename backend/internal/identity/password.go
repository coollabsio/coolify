package identity

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"app/internal/outbound"
	"app/internal/websession"
	"go.laravel.com/hash"
	"golang.org/x/crypto/bcrypt"
)

// HashPassword is Hash::make(). bcrypt reads only 72 bytes, and PHP drops the rest.
func HashPassword(password string) (string, error) {
	return hash.Hasher{Rounds: bcryptRounds()}.Make(password[:min(len(password), 72)])
}

// UnusablePassword is a password that nobody knows.
func UnusablePassword() string { return websession.Random(64) }

// AbsentPassword is a password hash for accounts that do not exist. Its check takes as long as a real one.
var AbsentPassword = sync.OnceValue(func() string {
	made, err := bcrypt.GenerateFromPassword([]byte(websession.Random(40)), bcryptRounds())
	if err != nil {
		panic(err)
	}
	return string(made)
})

func bcryptRounds() int {
	if rounds, err := strconv.Atoi(os.Getenv("BCRYPT_ROUNDS")); err == nil && rounds >= bcrypt.MinCost && rounds <= bcrypt.MaxCost {
		return rounds
	}
	return bcrypt.DefaultCost
}

// NewRememberToken ends the remember-me cookies of a user.
func NewRememberToken() string { return websession.Random(60) }

var (
	mixedCase  = regexp.MustCompile(`\p{Ll}.*\p{Lu}|\p{Lu}.*\p{Ll}`)
	anyLetter  = regexp.MustCompile(`\pL`)
	anySymbol  = regexp.MustCompile(`\p{Z}|\p{S}|\p{P}`)
	anyNumeral = regexp.MustCompile(`\pN`)
)

// WeakPassword is Password::min(8)->letters(), and with strict also ->mixedCase()->numbers()->symbols()->uncompromised().
func WeakPassword(ctx context.Context, client *outbound.Client, field, password string, strict bool) (out []string) {
	label := "The " + strings.ReplaceAll(field, "_", " ") + " field "
	if utf8.RuneCountInString(password) < 8 {
		out = append(out, label+"must be at least 8 characters.")
	}
	for _, rule := range []struct {
		pattern *regexp.Regexp
		message string
		applies bool
	}{{mixedCase, "one uppercase and one lowercase letter", strict}, {anyLetter, "one letter", true}, {anySymbol, "one symbol", strict}, {anyNumeral, "one number", strict}} {
		if rule.applies && !rule.pattern.MatchString(password) {
			out = append(out, label+"must contain at least "+rule.message+".")
		}
	}
	if len(out) == 0 && strict && leaked(ctx, client, password) {
		out = append(out, "The given "+strings.ReplaceAll(field, "_", " ")+" has appeared in a data leak. Please choose a different "+strings.ReplaceAll(field, "_", " ")+".")
	}
	return out
}

// leaked asks Have I Been Pwned with the first five digits of the hash. An error accepts the password, as in Laravel.
func leaked(ctx context.Context, client *outbound.Client, password string) bool {
	sum := sha1.Sum([]byte(password))
	digest := strings.ToUpper(hex.EncodeToString(sum[:]))
	response, err := client.Do(ctx, outbound.Request{Method: http.MethodGet, URL: "https://api.pwnedpasswords.com/range/" + digest[:5],
		Header: map[string]string{"Add-Padding": "1"}, Timeout: 30 * time.Second})
	if err != nil {
		log.Printf("web: check a password for leaks: %v", err)
		return false
	}
	if response.Status < 200 || response.Status >= 300 {
		return false
	}
	for line := range strings.SplitSeq(string(response.Body), "\n") {
		if suffix, count, found := strings.Cut(strings.TrimSpace(line), ":"); found && suffix == digest[5:] && strings.Trim(count, "0") != "" {
			return true
		}
	}
	return false
}
