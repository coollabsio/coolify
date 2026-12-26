package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/idtoken"
	"app/internal/outbound"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/websession"
)

const (
	oidcFlowTTL     = 10 * time.Minute
	oidcException   = `App\Auth\Oidc\Exceptions\OidcException`
	discoveryBroken = `App\Auth\Oidc\Exceptions\OidcDiscoveryException`
	jwksBroken      = `App\Auth\Oidc\Exceptions\OidcJwksException`
	loginExpired    = "OIDC login session expired. Please try again."
)

// discovery is the part of the OpenID Connect discovery document that the sign-in needs.
type discovery struct {
	Issuer    string `json:"issuer"`
	Authorize string `json:"authorization_endpoint"`
	Token     string `json:"token_endpoint"`
	Userinfo  string `json:"userinfo_endpoint"`
	JWKS      string `json:"jwks_uri"`
}

func isHTTPS(address string) bool {
	u, ok := phpvalue.ParseURL(address)
	return ok && u.Scheme == "https" && u.Host != ""
}

func fetchJSON(c *webauth.Context, address, broken string) (any, error) {
	response, err := send(c, outbound.Request{Method: "GET", URL: address, Header: map[string]string{"Accept": "application/json"}, Timeout: 15 * time.Second})
	if err != nil {
		return nil, brokenOAuth(broken, "Failed to fetch "+address+": "+err.Error())
	}
	if response.Status >= 400 {
		return nil, brokenOAuth(broken, fmt.Sprintf("%s returned HTTP %d", address, response.Status))
	}
	decoded, _ := apiwrite.Decode(response.Body)
	return decoded, nil
}

// discover reads the discovery document. PHP caches it as an object, so Go has its own key.
func discover(c *webauth.Context, issuer string) (*discovery, error) {
	if !isHTTPS(issuer) {
		return nil, brokenOAuth(discoveryBroken, "Issuer URL must be an absolute HTTPS URL.")
	}
	issuer = strings.TrimRight(issuer, "/")
	key := fmt.Sprintf("%soidc:discovery-json:%x", c.App.CachePrefix, sha256.Sum256([]byte(issuer)))
	d := &discovery{}
	if raw, err := c.App.Redis.Get(c, key).Bytes(); err == nil && json.Unmarshal(raw, d) == nil && d.JWKS != "" {
		return d, nil
	}
	decoded, err := fetchJSON(c, issuer+"/.well-known/openid-configuration", discoveryBroken)
	if err != nil {
		return nil, err
	}
	document, _ := decoded.(*apiwrite.Map)
	for name, target := range map[string]*string{"issuer": &d.Issuer, "authorization_endpoint": &d.Authorize, "token_endpoint": &d.Token, "userinfo_endpoint": &d.Userinfo, "jwks_uri": &d.JWKS} {
		if document != nil {
			*target, _ = document.Get(name).(string)
		}
		if phpvalue.Trim(*target) == "" {
			return nil, brokenOAuth(discoveryBroken, "Discovery document is missing required field: "+name)
		}
	}
	if strings.TrimRight(d.Issuer, "/") != issuer {
		return nil, brokenOAuth(discoveryBroken, "Discovery issuer does not match the configured issuer URL.")
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	return d, c.App.Redis.Set(c, key, raw, time.Hour).Err()
}

// keysOf reads the keys of the issuer. The cache and the limit for a refresh are shared with PHP.
func keysOf(c *webauth.Context, address string, refresh bool) (*apiwrite.Map, error) {
	if !isHTTPS(address) {
		return nil, brokenOAuth(jwksBroken, "JWKS URI must be an absolute HTTPS URL.")
	}
	key := fmt.Sprintf("oidc:jwks:%x", sha256.Sum256([]byte(address)))
	if refresh {
		first, err := c.App.Redis.SetNX(c, c.App.CachePrefix+key+":refresh", "b:1;", time.Minute).Result()
		if err != nil {
			return nil, err
		}
		refresh = first
	}
	if !refresh {
		if raw, err := c.App.Cached(c, key); err == nil && raw != "" {
			if stored, err := phpserialize.FromCache(raw); err == nil {
				if text, err := stored.MarshalJSON(); err == nil {
					decoded, _ := apiwrite.Decode(text)
					if jwks, ok := decoded.(*apiwrite.Map); ok {
						return jwks, nil
					}
				}
			}
		}
	}
	decoded, err := fetchJSON(c, address, jwksBroken)
	if err != nil {
		return nil, err
	}
	jwks, ok := decoded.(*apiwrite.Map)
	if ok {
		switch jwks.Get("keys").(type) {
		case []any, *apiwrite.Map:
		default:
			ok = false
		}
	}
	if !ok {
		return nil, brokenOAuth(jwksBroken, "JWKS endpoint returned an invalid payload without 'keys'.")
	}
	return jwks, c.App.Redis.Set(c, c.App.CachePrefix+key, phpserialize.From(jwks).ForCache(), 6*time.Hour).Err()
}

// scopeList is OauthSetting::scopeList().
func scopeList(scopes string) string {
	var out []string
	for scope := range strings.SplitSeq(strings.ReplaceAll(scopes, ",", " "), " ") {
		if scope = phpvalue.Trim(scope); scope != "" && scope != "0" && !slices.Contains(out, scope) {
			out = append(out, scope)
		}
	}
	if len(out) == 0 {
		return "openid email profile"
	}
	return strings.Join(out, " ")
}

func putFlowValue(c *webauth.Context, key, value string) {
	c.Session.Put(key, map[string]any{"value": value, "expires_at": c.App.Now().Add(oidcFlowTTL).Unix()})
}

// pullFlowValue returns "" for a value that this browser does not have, that was used, or that expired.
func pullFlowValue(c *webauth.Context, key string) string {
	entry := c.Session.Pull(key)
	value, _ := entry.Get("value").Str()
	if expires, ok := entry.Get("expires_at").Integer(); !ok || expires < c.App.Now().Unix() {
		return ""
	}
	return value
}

func startOIDC(c *webauth.Context, p *oauthProvider, state string) (string, error) {
	nonce := websession.Random(40)
	c.Session.Forget("oidc.nonce", "oidc.code_verifier")
	putFlowValue(c, "oidc.nonce."+state, nonce)
	query := append(p.authorization(scopeList(p.scopes), state), [2]string{"nonce", nonce})
	if p.usesPKCE() {
		random := make([]byte, 64)
		_, _ = rand.Read(random)
		verifier := base64.RawURLEncoding.EncodeToString(random)
		putFlowValue(c, "oidc.code_verifier."+state, verifier)
		challenge := sha256.Sum256([]byte(verifier))
		query = append(query, [2]string{"code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:])}, [2]string{"code_challenge_method", "S256"})
	}
	d, err := discover(c, strings.TrimRight(p.base.String, "/"))
	if err != nil {
		return "", err
	}
	return d.Authorize + "?" + query.encode(), nil
}

func (p *oauthProvider) usesPKCE() bool { return !p.pkce.Valid || p.pkce.Bool }

func oidcProfile(c *webauth.Context, p *oauthProvider, state string) (*oauthProfile, error) {
	var extra [][2]string
	if p.usesPKCE() {
		verifier := pullFlowValue(c, "oidc.code_verifier."+state)
		if verifier == "" {
			return nil, brokenOAuth(oidcException, loginExpired)
		}
		extra = append(extra, [2]string{"code_verifier", verifier})
	}
	d, err := discover(c, strings.TrimRight(p.base.String, "/"))
	if err != nil {
		return nil, err
	}
	tokens, err := exchange(c, p, d.Token, extra...)
	if err != nil {
		return nil, err
	}
	access, _ := tokens.Get("access_token").(string)
	id, _ := tokens.Get("id_token").(string)
	if access == "" || id == "" {
		return nil, brokenOAuth(oidcException, "OIDC token endpoint did not return required tokens.")
	}
	nonce := pullFlowValue(c, "oidc.nonce."+state)
	if nonce == "" {
		return nil, brokenOAuth(oidcException, loginExpired)
	}
	claims, err := verifyIDToken(c, p, d, id, nonce)
	if err != nil {
		return nil, err
	}
	info, err := ask(c, outbound.Request{Method: "GET", URL: d.Userinfo, Token: access, Header: map[string]string{"Accept": "application/json"},
		ConnectTimeout: 5 * time.Second, Timeout: 10 * time.Second})
	if err != nil {
		return nil, err
	}
	// Another subject means that the userinfo is about another user.
	if subject, _ := info.Get("sub").(string); subject != "" && subject != claims.Get("sub") {
		return nil, brokenOAuth(oidcException, "OIDC userinfo subject does not match the id_token subject.")
	}
	verified := verifiesEmail(claims, info)
	merged := info
	for _, name := range claims.Keys() {
		merged.Set(name, claims.Get(name))
	}
	profile := &oauthProfile{id: merged.Get("sub"), name: fullName(merged), email: merged.Get("email"), raw: merged, verified: verified}
	profile.issuer, _ = claims.Get("iss").(string)
	profile.subject, _ = claims.Get("sub").(string)
	return profile, nil
}

func verifyIDToken(c *webauth.Context, p *oauthProvider, d *discovery, token, nonce string) (*apiwrite.Map, error) {
	want := idtoken.Expected{Issuer: d.Issuer, Audience: p.client, Nonce: nonce, Skew: 60}
	if p.skew.Valid {
		want.Skew = p.skew.Int64
	}
	var err error
	// The issuer can have a new key since the keys were cached.
	for _, refresh := range []bool{false, true} {
		var jwks, claims *apiwrite.Map
		if jwks, err = keysOf(c, d.JWKS, refresh); err != nil {
			return nil, err
		}
		if claims, err = idtoken.Verify(token, jwks, want, c.App.Now().Unix()); err == nil {
			return claims, nil
		}
		if !errors.Is(err, idtoken.ErrUnknownKey) {
			return nil, brokenOAuth(`App\Auth\Oidc\Exceptions\OidcTokenException`, err.Error())
		}
	}
	return nil, brokenOAuth(`App\Auth\Oidc\Exceptions\OidcSigningKeyNotFoundException`, err.Error())
}

// verifiesEmail tells whether the source of the address also verified it. The ID token has priority over the userinfo. Its
// address can be verified by the userinfo of the same user, when that has the same address.
func verifiesEmail(claims, info *apiwrite.Map) bool {
	address, _ := claims.Get("email").(string)
	other, _ := info.Get("email").(string)
	known := info.Get("sub") != nil && info.Get("sub") == claims.Get("sub")
	if claims.Get("email") == nil {
		return known && emailVerified(info)
	}
	return emailVerified(claims) || known && address != "" && strings.EqualFold(address, other) && emailVerified(info)
}

func emailVerified(claims *apiwrite.Map) bool {
	return claims.Get("email_verified") == true || claims.Get("xms_edov") == true
}

func fullName(user *apiwrite.Map) any {
	if name, _ := user.Get("name").(string); name != "" {
		return name
	}
	if name := phpvalue.Trim(apiwrite.String(user.Get("given_name")) + " " + apiwrite.String(user.Get("family_name"))); name != "" {
		return name
	}
	return nil
}
