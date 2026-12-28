package credentials

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash/crc32"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/idtoken"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/models"

	"go.laravel.com/str"
)

const (
	clockSkew           = 60
	jwksTTL             = time.Hour
	jwksRefreshCooldown = time.Minute
	maxJWKSBytes        = 5 << 20
	// The validator accepts a token for clockSkew after its exp, so a redemption is kept longer.
	redemptionSkew = 120
	exchangeLimit  = 90 * time.Second
	databaseTime   = "2006-01-02 15:04:05"
)

// Abilities that an issued token can have. Root and terminal need a token that a person holds.
var publisherAbilities = []string{"read", "read:sensitive", "write", "write:sensitive", "deploy", "delete"}

// refusedToken is TrustedPublisherException. message is for the client, and the rest is for the audit log.
type refusedToken struct {
	message, reason string
	issuer, detail  any
}

func (e *refusedToken) Error() string { return e.reason }

// jwksError means that the keys of an issuer cannot be read.
type jwksError struct{ message string }

func (e *jwksError) Error() string { return e.message }

// ExchangeOIDCToken is TrustedPublisherTokenController::exchange().
func ExchangeOIDCToken(c *apiwrite.Call) (*apiwrite.Response, error) {
	in := postFields(c)
	errs := in.Validate(nil, apiwrite.F("token", "required|string|max:16384"), apiwrite.F("publisher", "nullable|string|max:255"))
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	secret, seconds, err := exchange(c, apiwrite.String(in.Get("token")), in.Text("publisher"))
	var refused *refusedToken
	if errors.As(err, &refused) {
		if text, ok := refused.issuer.(string); ok {
			refused.issuer = limitText(text, 255)
		}
		context := apiwrite.M("reason", refused.reason, "issuer", refused.issuer, "detail", refused.detail)
		if err := c.TrustedPublisherFailure(context); err != nil {
			return nil, err
		}
		return apiwrite.Message(http.StatusUnauthorized, refused.message)
	}
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusOK, apiwrite.M("access_token", secret, "token_type", "Bearer", "expires_in", seconds))
}

// limitText is Str::limit().
func limitText(text string, columns int) string {
	if short := phpvalue.Limit(text, columns); short != text {
		return short + "..."
	}
	return text
}

// postFields is $request->post(): the fields of a JSON body or of a form.
func postFields(c *apiwrite.Call) apiwrite.Input {
	kind := c.R.Header.Get("Content-Type")
	if strings.Contains(kind, "/json") || strings.Contains(kind, "+json") {
		return c.JSONFields()
	}
	fields := apiwrite.M()
	c.R.Body = http.MaxBytesReader(nil, c.R.Body, 1<<20)
	if err := c.R.ParseMultipartForm(1 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return apiwrite.Input{Map: fields}
	}
	for _, name := range []string{"token", "publisher"} {
		if values := c.R.PostForm[name]; len(values) > 0 {
			if text := phpvalue.Trim(values[len(values)-1]); text != "" {
				fields.Set(name, text)
			}
		}
	}
	return apiwrite.Input{Map: fields}
}

// exchange issues a token for the publisher that matches the ID token. With a UUID, only this publisher can accept it, so the
// publishers of other teams cannot make the match ambiguous.
func exchange(c *apiwrite.Call, token, uuid string) (string, int64, error) {
	issuer := unverifiedIssuer(token)
	if issuer == "" {
		return "", 0, &refusedToken{message: "The ID token is malformed.", reason: "malformed_token"}
	}
	// Only issuers that a publisher names are fetched, so a token cannot make Coolify call any other URL.
	publishers, err := models.List[models.TrustedPublisher](c.Ctx, "", "issuer=$1 AND ($2='' OR uuid=$2)", issuer, uuid)
	if err != nil {
		return "", 0, err
	}
	if len(publishers) == 0 {
		reason := "unknown_issuer"
		if uuid != "" {
			reason = "unknown_publisher"
		}
		return "", 0, &refusedToken{"No trusted publisher matches this token.", reason, issuer, nil}
	}
	c.SlowReply(exchangeLimit)
	if err := c.Commit(); err != nil {
		return "", 0, err
	}

	type match struct {
		publisher *models.TrustedPublisher
		claims    *apiwrite.Map
	}
	var matches []match
	var subject, failure any
	audiences := []string{}
	for _, p := range publishers {
		if !slices.Contains(audiences, p.Audience) {
			audiences = append(audiences, p.Audience)
		}
	}
	for _, audience := range audiences {
		claims, err := verifyForAudience(c, token, issuer, audience)
		if c.Ctx.Err() != nil {
			return "", 0, c.Ctx.Err()
		}
		if err != nil {
			failure = err.Error()
			// The keys are the same for each audience, and a failed fetch is not cached: do not fetch again.
			if _, stop := errors.AsType[*jwksError](err); stop {
				break
			}
			continue
		}
		subject = claims.Get("sub")
		for _, p := range publishers {
			if p.Audience != audience {
				continue
			}
			ok, err := matchesClaims(p, claims)
			if err != nil {
				return "", 0, err
			}
			if ok {
				matches = append(matches, match{p, claims})
			}
		}
	}
	switch {
	case len(matches) > 1:
		uuids := []string{}
		for _, m := range matches {
			uuids = append(uuids, m.publisher.UUID)
		}
		return "", 0, &refusedToken{"More than one trusted publisher matches this token. Send the UUID of your publisher in the publisher field.", "ambiguous_publisher", issuer, "Matching publishers: " + strings.Join(uuids, ", ")}
	case len(matches) == 1:
		return issue(c, matches[0].publisher, issuer, matches[0].claims)
	case subject != nil:
		return "", 0, &refusedToken{"No trusted publisher matches this token.", "no_matching_publisher", issuer, "Verified subject: " + apiwrite.String(subject)}
	}
	return "", 0, &refusedToken{"The ID token is not valid for a trusted publisher of this issuer.", "invalid_token", issuer, failure}
}

func unverifiedIssuer(token string) string {
	segments := strings.Split(token, ".")
	if len(segments) != 3 {
		return ""
	}
	raw, _ := idtoken.Base64(segments[1], true)
	decoded, _ := apiwrite.Decode([]byte(raw))
	payload, ok := decoded.(*apiwrite.Map)
	if !ok {
		return ""
	}
	issuer, _ := payload.Get("iss").(string)
	return issuer
}

// matchesClaims is TrustedPublisher::matches(): `*` in the subject matches any text, and
// each extra claim has exactly the configured value.
func matchesClaims(p *models.TrustedPublisher, claims *apiwrite.Map) (bool, error) {
	pattern, err := regexp.Compile(`(?s)\A` + strings.ReplaceAll(regexp.QuoteMeta(p.Subject), `\*`, `.*`) + `\z`)
	if err != nil {
		return false, err
	}
	if !pattern.MatchString(apiwrite.String(claims.Get("sub"))) {
		return false, nil
	}
	if p.Claims == nil {
		return true, nil
	}
	stored, err := apiwrite.Decode([]byte(*p.Claims))
	if err != nil {
		return false, err
	}
	expected := idtoken.Array(stored)
	for _, name := range expected.Keys() {
		var actual string
		switch value := claims.Get(name).(type) {
		case string, int64, float64:
			actual = apiwrite.String(value)
		case bool:
			actual = fmt.Sprint(value)
		default:
			return false, nil
		}
		if actual != apiwrite.String(expected.Get(name)) {
			return false, nil
		}
	}
	return true, nil
}

func verifyForAudience(c *apiwrite.Call, token, issuer, audience string) (*apiwrite.Map, error) {
	jwks, err := issuerKeys(c, issuer, false)
	if err != nil {
		return nil, err
	}
	want := idtoken.Expected{Issuer: issuer, Audience: audience, Skew: clockSkew}
	claims, err := idtoken.Verify(token, jwks, want, c.Now().Unix())
	if !errors.Is(err, idtoken.ErrUnknownKey) {
		return claims, err
	}
	// The issuer can have a new key since the keys were cached.
	if jwks, err = issuerKeys(c, issuer, true); err != nil {
		return nil, err
	}
	return idtoken.Verify(token, jwks, want, c.Now().Unix())
}

// issuerKeys keeps the JWKS document of an issuer for an hour. The key differs from
// the one of PHP, which stores a serialized array. The refresh cooldown is shared.
func issuerKeys(c *apiwrite.Call, issuer string, refresh bool) (*apiwrite.Map, error) {
	redis, prefix, hash := c.Effects.Redis, c.Effects.Prefix, sha256.Sum256([]byte(issuer))
	key := fmt.Sprintf("%strusted-publisher:jwks-json:%x", prefix, hash)
	if refresh {
		first, err := redis.SetNX(c.Ctx, fmt.Sprintf("%strusted-publisher:jwks:%x:refresh", prefix, hash), "b:1;", jwksRefreshCooldown).Result()
		if err != nil {
			return nil, err
		}
		refresh = first
	}
	if !refresh {
		if raw, err := redis.Get(c.Ctx, key).Bytes(); err == nil {
			if stored, err := apiwrite.Decode(raw); err == nil {
				if jwks, ok := stored.(*apiwrite.Map); ok {
					return jwks, nil
				}
			}
		}
	}
	// A failed refresh keeps the cached keys, so tokens with a known key still work.
	jwks, err := fetchKeys(c, issuer)
	if err != nil {
		return nil, err
	}
	raw, err := apiwrite.Encode(jwks)
	if err != nil {
		return nil, err
	}
	return jwks, redis.Set(c.Ctx, key, raw, jwksTTL).Err()
}

func fetchKeys(c *apiwrite.Call, issuer string) (*apiwrite.Map, error) {
	discovery, err := fetchDocument(c, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration")
	if err != nil {
		return nil, err
	}
	url, ok := discovery.Get("jwks_uri").(string)
	if !ok || discovery.Get("issuer") != issuer {
		return nil, &jwksError{"The discovery document does not match the issuer."}
	}
	jwks, err := fetchDocument(c, url)
	if err != nil {
		return nil, err
	}
	switch jwks.Get("keys").(type) {
	case []any, *apiwrite.Map:
		return jwks, nil
	}
	return nil, &jwksError{"The JWKS document has no keys."}
}

func fetchDocument(c *apiwrite.Call, url string) (*apiwrite.Map, error) {
	if parsed, ok := phpvalue.ParseURL(url); !ok || parsed.Scheme != "https" {
		return nil, &jwksError{"Only HTTPS URLs are allowed."}
	}
	// Any team member can name an issuer, so the rule checks the address and no redirect is followed.
	response, err := c.HTTP.Do(c.Ctx, outbound.Request{Method: "GET", URL: url, Header: map[string]string{"Accept": "application/json"},
		Rule: &outbound.Rule{}, Redirects: outbound.NoRedirects, Timeout: 10 * time.Second, MaxBytes: maxJWKSBytes})
	if err != nil {
		return nil, &jwksError{"Failed to fetch " + url + ": " + err.Error()}
	}
	document, _ := apiwrite.Decode(response.Body)
	if response.Status < 400 {
		switch value := document.(type) {
		case *apiwrite.Map:
			return value, nil
		case []any:
			return idtoken.Array(value), nil
		}
	}
	return nil, &jwksError{fmt.Sprintf("%s returned HTTP %d or invalid JSON.", url, response.Status)}
}

func issue(c *apiwrite.Call, p *models.TrustedPublisher, issuer string, claims *apiwrite.Map) (string, int64, error) {
	stored, err := apiwrite.Decode([]byte(p.Abilities))
	if err != nil {
		return "", 0, err
	}
	abilities, encoded := []string{}, []any{}
	list := idtoken.Array(stored)
	for _, key := range list.Keys() {
		if ability := apiwrite.String(list.Get(key)); slices.Contains(publisherAbilities, ability) {
			abilities, encoded = append(abilities, ability), append(encoded, ability)
		}
	}
	// The token never has more access than its owner has now, also when the owner lost access after creating the publisher.
	held := false
	if len(abilities) > 0 {
		var scopes []byte
		if p.Scopes != nil {
			scopes = []byte(*p.Scopes)
		}
		if held, err = access.UserHolds(c.Ctx, c.DB, p.UserID, p.TeamID, abilities, scopes); err != nil {
			return "", 0, err
		}
	}
	if !held {
		return "", 0, &refusedToken{"The owner of the trusted publisher no longer has this access.", "owner_lacks_access", issuer, nil}
	}

	entropy := str.Random(40)
	secret := fmt.Sprintf("%s%08x", entropy, crc32.ChecksumIEEE([]byte(entropy)))
	now := c.Now().Truncate(time.Second)
	expires := now.Add(time.Duration(p.TokenTTLMinutes) * time.Minute)
	var token *models.PersonalAccessToken
	err = c.Savepoint(func() error {
		if err := redeem(c, issuer, claims); err != nil {
			return err
		}
		if _, err := models.DeleteWhere[models.PersonalAccessToken](c.Ctx, "trusted_publisher_id=$1 AND expires_at<$2::timestamp", p.ID, now.Format(databaseTime)); err != nil {
			return err
		}
		var scopes any
		if p.Scopes != nil {
			var err error
			if scopes, err = apiwrite.Decode([]byte(*p.Scopes)); err != nil {
				return err
			}
		}
		var err error
		token, err = models.CreateQuietly[models.PersonalAccessToken](c.Ctx, apiwrite.M("tokenable_type", `App\Models\User`, "tokenable_id", p.UserID, "name", p.Name+" (OIDC)",
			"token", fmt.Sprintf("%x", sha256.Sum256([]byte(secret))), "abilities", encoded, "expires_at", expires, "team_id", fmt.Sprint(p.TeamID), "scopes", scopes, "trusted_publisher_id", p.ID))
		if err != nil {
			return err
		}
		return models.UpdateQuietly(c.Ctx, p, apiwrite.M("last_used_at", now))
	})
	if err != nil {
		return "", 0, err
	}
	first := func(names ...string) any {
		for _, name := range names {
			if value := claims.Get(name); value != nil {
				return value
			}
		}
		return nil
	}
	err = c.Audit("api.trusted_publisher.token_issued", apiwrite.M(
		"team_id", p.TeamID, "trusted_publisher_uuid", p.UUID, "trusted_publisher_name", p.Name, "owner_user_id", p.UserID, "subject", claims.Get("sub"),
		"repository", first("repository", "project_path"), "run_id", first("run_id", "pipeline_id"), "abilities", encoded,
		"expires_at", expires.Format("2006-01-02T15:04:05-07:00")))
	return fmt.Sprintf("%d|%s", token.ID, secret), p.TokenTTLMinutes * 60, err
}

// redeem records the ID token, because a token can be exchanged only once. The unique
// hash also stops a second request that runs at the same time.
func redeem(c *apiwrite.Call, issuer string, claims *apiwrite.Map) error {
	id, _ := claims.Get("jti").(string)
	if id == "" {
		return &refusedToken{"The ID token has no jti claim.", "missing_jti", issuer, nil}
	}
	if _, err := c.Tx.ExecContext(c.Ctx, "DELETE FROM trusted_publisher_redemptions WHERE expires_at<$1::timestamp", c.Now().Format(databaseTime)); err != nil {
		return err
	}
	expires := time.Unix(apiwrite.Int(claims.Get("exp"))+redemptionSkew, 0).UTC()
	result, err := c.Tx.ExecContext(c.Ctx, "INSERT INTO trusted_publisher_redemptions(token_hash,expires_at) VALUES($1,$2::timestamp) ON CONFLICT DO NOTHING",
		fmt.Sprintf("%x", sha256.Sum256([]byte(issuer+"|"+id))), expires.Format(databaseTime))
	if err != nil {
		return err
	}
	added, err := result.RowsAffected()
	if err == nil && added == 0 {
		err = &refusedToken{"The ID token was already exchanged.", "replayed_token", issuer, nil}
	}
	return err
}
