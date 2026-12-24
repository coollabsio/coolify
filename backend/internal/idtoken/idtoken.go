// Package idtoken verifies the RS256 ID tokens of OpenID Connect issuers, as App\Auth\Oidc\OidcTokenValidator does.
package idtoken

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
)

const rsaMinimumLen = 2048

// ErrUnknownKey means that the JWKS document has no key with the kid of the token. The issuer can have a new key since
// the document was cached.
var ErrUnknownKey = errors.New("No matching JWKS key found for id_token kid.")

// Base64 is base64_decode() of base64url text. Without strict it skips every
// character that is not in the alphabet.
func Base64(text string, strict bool) (string, bool) {
	kept, padding := make([]byte, 0, len(text)), 0
	for _, char := range []byte(text) {
		switch {
		case char == '-':
			char = '+'
		case char == '_':
			char = '/'
		}
		switch {
		case char == '=':
			padding++
			continue
		case char >= 'A' && char <= 'Z', char >= 'a' && char <= 'z', char >= '0' && char <= '9', char == '+', char == '/':
		case strict && !strings.ContainsRune(" \t\r\n", rune(char)):
			return "", false
		default:
			continue
		}
		if strict && padding > 0 {
			return "", false
		}
		kept = append(kept, char)
	}
	if strict && (len(kept)%4 == 1 || padding > 0 && (padding > 2 || (len(kept)+padding)%4 != 0)) {
		return "", false
	}
	if len(kept)%4 == 1 {
		kept = kept[:len(kept)-1]
	}
	decoded, err := base64.RawStdEncoding.DecodeString(string(kept))
	return string(decoded), err == nil
}

// verificationKey is a key of a JWKS document. public is nil for a type that cannot verify RS256.
type verificationKey struct {
	public    *rsa.PublicKey
	algorithm string
	refusal   string
}

// signingKeys is JWK::parseKeySet() for the keys that may sign, with RS256 as the default algorithm.
func signingKeys(jwks *apiwrite.Map) (map[string]verificationKey, error) {
	keys, index := map[string]verificationKey{}, 0
	all := Array(jwks.Get("keys"))
	for _, name := range all.Keys() {
		item := all.Get(name)
		if list, ok := item.([]any); ok {
			item = Array(list)
		}
		jwk, ok := item.(*apiwrite.Map)
		if !ok || jwk.Get("use") != nil && jwk.Get("use") != "sig" {
			continue
		}
		kid := strconv.Itoa(index)
		if value := jwk.Get("kid"); value != nil {
			kid = apiwrite.String(value)
		}
		index++
		key, supported, err := parseKey(jwk)
		if err != nil {
			return nil, err
		}
		if supported {
			keys[kid] = key
		}
	}
	switch {
	case index == 0:
		return nil, errors.New("JWK Set did not contain any keys")
	case len(keys) == 0:
		return nil, errors.New("No supported algorithms found in JWK Set")
	}
	return keys, nil
}

func parseKey(jwk *apiwrite.Map) (key verificationKey, supported bool, err error) {
	if jwk.Len() == 0 {
		return key, false, errors.New("JWK must not be empty")
	}
	if jwk.Get("kty") == nil {
		return key, false, errors.New(`JWK must contain a "kty" parameter`)
	}
	key.algorithm = "RS256"
	if value := jwk.Get("alg"); value != nil {
		key.algorithm = apiwrite.String(value)
	}
	switch jwk.Get("kty") {
	case "RSA":
		if apiwrite.Bool(jwk.Get("d")) {
			return key, false, errors.New("RSA private keys are not supported")
		}
		if jwk.Get("n") == nil || jwk.Get("e") == nil {
			return key, false, errors.New(`RSA keys must contain values for both "n" and "e"`)
		}
		n, _ := Base64(apiwrite.String(jwk.Get("n")), false)
		e, _ := Base64(apiwrite.String(jwk.Get("e")), false)
		key.public = &rsa.PublicKey{N: new(big.Int).SetBytes([]byte(n))}
		if exponent := new(big.Int).SetBytes([]byte(e)); exponent.IsInt64() && exponent.Int64() <= math.MaxInt32 {
			key.public.E = int(exponent.Int64())
		}
		if key.public.N.BitLen() < rsaMinimumLen {
			key.refusal = "Provided key is too short"
		}
	case "EC":
		curve := jwk.Get("crv")
		switch {
		case jwk.Get("d") != nil:
			return key, false, errors.New("Key data must be for a public key")
		case !apiwrite.Bool(curve):
			return key, false, errors.New("crv not set")
		case slices.Contains([]any{"P-521", "Ed25519", "Ed448", "X25519", "X448"}, curve):
			return key, false, nil
		case !slices.Contains([]any{"P-256", "secp256k1", "P-384"}, curve):
			return key, false, errors.New("Unrecognised EC curve")
		case !apiwrite.Bool(jwk.Get("x")) || !apiwrite.Bool(jwk.Get("y")):
			return key, false, errors.New("x and y not set")
		}
		key.refusal = "Provided key is too short"
	case "OKP":
		switch {
		case jwk.Get("d") != nil:
			return key, false, errors.New("Key data must be for a public key")
		case jwk.Get("crv") == nil:
			return key, false, errors.New("crv not set")
		case jwk.Get("crv") != "Ed25519":
			return key, false, errors.New("Unrecognised or unsupported OKP key subtype")
		case !apiwrite.Bool(jwk.Get("x")):
			return key, false, errors.New("x not set")
		}
		key.refusal = "OpenSSL unable to validate key"
	case "oct":
		if jwk.Get("k") == nil {
			return key, false, errors.New("k not set")
		}
		if secret, _ := Base64(apiwrite.String(jwk.Get("k")), false); secret == "" || secret == "0" {
			return key, false, errors.New("Key material must not be empty")
		}
		key.refusal = "OpenSSL unable to validate key"
	default:
		return key, false, nil
	}
	if key.algorithm == "" || key.algorithm == "0" {
		return key, false, errors.New("Algorithm must not be empty")
	}
	return key, true, nil
}

// claimNumber reads a number or a numeric string, as is_numeric() accepts it.
func claimNumber(value any) (float64, bool) {
	text := ""
	switch v := value.(type) {
	case int64:
		return float64(v), true
	case float64:
		return v, true
	case string:
		text = strings.Trim(v, " \t\n\r\v\f")
	}
	if text == "" || strings.Trim(text, "0123456789+-.eE") != "" {
		return 0, false
	}
	number, err := strconv.ParseFloat(text, 64)
	return number, err == nil || errors.Is(err, strconv.ErrRange)
}

func tokenKid(header string) (string, error) {
	raw, ok := Base64(header, true)
	if !ok {
		return "", errors.New("Invalid base64url value in id_token header.")
	}
	decoded, _ := apiwrite.Decode([]byte(raw))
	fields, ok := decoded.(*apiwrite.Map)
	if _, list := decoded.([]any); !ok && !list {
		return "", errors.New("id_token header contains invalid JSON.")
	}
	// Only RS256: any other value would let the sender choose how the key is used.
	if fields == nil || fields.Get("alg") != "RS256" {
		return "", errors.New("id_token uses a disallowed algorithm.")
	}
	kid, _ := fields.Get("kid").(string)
	if kid == "" {
		return "", errors.New("id_token header is missing kid.")
	}
	return kid, nil
}

// Expected is what a token must have.
type Expected struct {
	Issuer, Audience string
	// Nonce is the value of the sign-in, or "" for a token that no browser asked for.
	Nonce string
	// Skew is the accepted clock difference in seconds.
	Skew int64
}

// Verify checks the signature, the times and the claims of a token.
func Verify(token string, jwks *apiwrite.Map, want Expected, now int64) (*apiwrite.Map, error) {
	segments := strings.Split(token, ".")
	if len(segments) != 3 {
		return nil, errors.New("Malformed id_token.")
	}
	kid, err := tokenKid(segments[0])
	if err != nil {
		return nil, err
	}
	keys, err := signingKeys(jwks)
	if err != nil {
		return nil, errors.New("Unable to parse JWKS: " + err.Error())
	}
	key, ok := keys[kid]
	if !ok {
		return nil, ErrUnknownKey
	}
	raw, _ := Base64(segments[1], false)
	decoded, _ := apiwrite.Decode([]byte(raw))
	claims, ok := decoded.(*apiwrite.Map)
	if !ok {
		return nil, errors.New("id_token validation failed: Payload must be a JSON object")
	}
	if err := verifySignature(segments, key, claims, want.Skew, now); err != nil {
		return nil, errors.New("id_token validation failed: " + err.Error())
	}
	return claims, assertClaims(claims, want)
}

func verifySignature(segments []string, key verificationKey, claims *apiwrite.Map, skew, now int64) error {
	for _, name := range []string{"iat", "nbf", "exp"} {
		if _, ok := claimNumber(claims.Get(name)); !ok && claims.Get(name) != nil {
			return errors.New("Payload " + name + " must be a number")
		}
	}
	if key.algorithm != "RS256" {
		return errors.New("Incorrect key for this algorithm")
	}
	if key.refusal != "" {
		return errors.New(key.refusal)
	}
	signature, _ := Base64(segments[2], false)
	digest := sha256.Sum256([]byte(segments[0] + "." + segments[1]))
	if rsa.VerifyPKCS1v15(key.public, crypto.SHA256, digest[:], []byte(signature)) != nil {
		return errors.New("Signature verification failed")
	}
	for _, name := range []string{"nbf", "iat"} {
		start, ok := claimNumber(claims.Get(name))
		if !ok {
			continue
		}
		if start = math.Floor(start); start > float64(now+skew) {
			return errors.New("Cannot handle token with " + name + " prior to " + time.Unix(int64(start), 0).UTC().Format("2006-01-02T15:04:05-07:00"))
		}
		break
	}
	if expires, ok := claimNumber(claims.Get("exp")); ok && float64(now-skew) >= expires {
		return errors.New("Expired token")
	}
	return nil
}

func assertClaims(claims *apiwrite.Map, want Expected) error {
	client := want.Audience
	if claims.Get("exp") == nil {
		return errors.New("id_token is missing the exp claim.")
	}
	if claims.Get("iss") != want.Issuer {
		return errors.New("id_token issuer does not match discovery issuer.")
	}
	audience, _ := claims.Get("aud").([]any)
	if single, ok := claims.Get("aud").(string); ok {
		audience = []any{single}
	}
	azp := claims.Get("azp")
	switch {
	case !slices.ContainsFunc(audience, func(item any) bool { return item == client }):
		return errors.New("id_token audience does not include configured client id.")
	case len(audience) > 1 && azp != client:
		return errors.New("id_token azp is required when aud contains multiple values and must match configured client id.")
	case azp != nil && azp != client:
		return errors.New("id_token azp does not match configured client id.")
	}
	if want.Nonce != "" && claims.Get("nonce") != want.Nonce {
		return errors.New("id_token nonce does not match.")
	}
	if subject, _ := claims.Get("sub").(string); subject == "" {
		return errors.New("id_token subject is missing or invalid.")
	}
	return nil
}

// Array gives a list the keys that it has in PHP. Other values give an empty map.
func Array(value any) *apiwrite.Map {
	out := apiwrite.M()
	switch v := value.(type) {
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			out.Set(key, v.Get(key))
		}
	case []any:
		for i, item := range v {
			out.Set(strconv.Itoa(i), item)
		}
	}
	return out
}
