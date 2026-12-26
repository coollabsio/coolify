package webauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/websession"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
)

// The ceremonies use the protocol package of go-webauthn and not its webauthn package, which keeps the state of a
// ceremony and the stored credential in own formats. PHP must read both.

const (
	passkeyTimeout       = 60000
	registrationOptions  = "passkey.registration_options"
	verificationOptions  = "passkey.verification_options"
	passkeyBroken        = "Unable to verify passkey. Please try again."
	passkeyUnknown       = "Passkey not recognized. It may have been removed from your account."
	passkeyUnregistrable = "Unable to register passkey. Please try again."
)

// passkeyAlgorithms are ES256 and RS256, in the order that PHP offers them.
var passkeyAlgorithms = []protocol.CredentialParameter{
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES256},
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgRS256},
}

var base64URL = base64.RawURLEncoding

func (a *App) registerPasskeys() {
	a.Handle("passkey.login-options", func(c *Context) (*Response, error) { return c.askForPasskey(nil) })
	a.Handle("passkey.login", (*Context).passkeyLogin)
	a.Handle("passkey.confirm-options", func(c *Context) (*Response, error) { return c.askForPasskey(c.User) })
	a.Handle("passkey.confirm", (*Context).passkeyConfirm)
	a.Handle("passkey.registration-options", (*Context).askForNewPasskey)
	a.Handle("passkey.store", (*Context).storePasskey)
	a.Handle("passkey.destroy", (*Context).destroyPasskey)
	a.Handle("profile.passkeys.confirm", func(c *Context) (*Response, error) {
		// RequirePassword ran before this handler.
		c.Session.Flash("status", "passkey-add")
		page := c.Path("profile")
		if ui := c.Query("ui"); ui == "livewire" || ui == "svelte" {
			page += "?ui=" + ui
		}
		return c.Redirect(page), nil
	})
	a.Handle("profile.passkeys.destroy", (*Context).removePasskey)
}

// passkeyOptions are the parts of the stored options that a check needs. PHP and Go write the same JSON.
type passkeyOptions struct {
	Challenge string `json:"challenge"`
	RPID      string `json:"rpId"`
	RP        struct {
		ID string `json:"id"`
	} `json:"rp"`
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	Allowed []struct {
		ID string `json:"id"`
	} `json:"allowCredentials"`
}

func newChallenge() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	return base64URL.EncodeToString(raw)
}

// userHandle is User::getPasskeyUserHandle(). It does not tell the user id to the authenticator.
func (a *App) userHandle(user int64) string {
	mac := hmac.New(sha256.New, []byte(Setting("PASSKEYS_USER_HANDLE_SECRET", a.Key)))
	mac.Write([]byte("users|" + strconv.FormatInt(user, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

// descriptors lists the passkeys of a user for the browser.
func (c *Context) descriptors(user int64) ([]any, error) {
	rows, err := c.App.DB.QueryContext(c, `SELECT credential_id FROM passkeys WHERE user_id=$1 ORDER BY id`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []any{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		list = append(list, apiwrite.M("type", "public-key", "id", id))
	}
	return list, rows.Err()
}

func (c *Context) sendOptions(key string, options *apiwrite.Map) (*Response, error) {
	raw, err := apiwrite.Encode(options)
	if err != nil {
		return nil, err
	}
	c.Session.Put(key, string(raw))
	// The browser refuses a null here.
	if selection, ok := options.Get("authenticatorSelection").(*apiwrite.Map); ok {
		selection.Delete("authenticatorAttachment")
	}
	return c.JSON(http.StatusOK, inertia.P("options", options))
}

// askForPasskey starts a login, or the confirmation of the signed-in user.
func (c *Context) askForPasskey(user *User) (*Response, error) {
	party, err := c.relyingParty()
	if err != nil {
		return nil, err
	}
	options := apiwrite.M("challenge", newChallenge(), "timeout", passkeyTimeout, "rpId", party.id)
	list := []any{}
	if user != nil {
		if list, err = c.descriptors(user.ID); err != nil {
			return nil, err
		}
	}
	options.Set("allowCredentials", list)
	options.Set("userVerification", "required")
	return c.sendOptions(verificationOptions, options)
}

func (c *Context) askForNewPasskey() (*Response, error) {
	party, err := c.relyingParty()
	if err != nil {
		return nil, err
	}
	known, err := c.descriptors(c.User.ID)
	if err != nil {
		return nil, err
	}
	algorithms := []any{}
	for _, p := range passkeyAlgorithms {
		algorithms = append(algorithms, apiwrite.M("type", string(p.Type), "alg", int64(p.Algorithm)))
	}
	return c.sendOptions(registrationOptions, apiwrite.M(
		"challenge", newChallenge(), "timeout", passkeyTimeout,
		"rp", apiwrite.M("id", party.id, "name", party.id),
		"user", apiwrite.M("id", base64URL.EncodeToString([]byte(c.App.userHandle(c.User.ID))), "name", c.User.Email, "displayName", c.User.Name),
		"pubKeyCredParams", algorithms,
		"authenticatorSelection", apiwrite.M("requireResidentKey", true, "authenticatorAttachment", nil, "userVerification", "required", "residentKey", "required"),
		"attestation", "none", "excludeCredentials", known,
	))
}

// credential validates the credential of the form and returns it as JSON, with only the known fields.
func (c *Context) credential(rules ...apiwrite.FieldRules) ([]byte, error) {
	rules = append(rules, apiwrite.F("credential", "required|array"), apiwrite.F("credential.id", "required|string"), apiwrite.F("credential.rawId", "required|string"),
		apiwrite.F("credential.type", "required|string|in:public-key"), apiwrite.F("credential.response", "required|array"))
	if errs := c.Form().Validate(nil, rules...); errs.Any() {
		return nil, Errors(errs)
	}
	given, _ := c.Input["credential"].(map[string]any)
	answer, _ := given["response"].(map[string]any)
	response := map[string]any{}
	for _, name := range []string{"clientDataJSON", "attestationObject", "transports", "authenticatorData", "signature", "userHandle"} {
		value := answer[name]
		if form, ok := value.(map[string]any); ok {
			// A form can send a list with the keys 0, 1 and so on.
			list := make([]any, 0, len(form))
			for i := range len(form) {
				list = append(list, form[strconv.Itoa(i)])
			}
			value = list
		}
		if value != nil {
			response[name] = value
		}
	}
	return json.Marshal(map[string]any{"id": given["id"], "rawId": given["rawId"], "type": given["type"], "response": response})
}

// pullOptions takes the options out of the session, so that nobody can send an answer of an authenticator again.
func (c *Context) pullOptions(key, expired string) (*passkeyOptions, *relyingParty, error) {
	raw, _ := c.Session.Pull(key).Str()
	options := &passkeyOptions{}
	if raw == "" || json.Unmarshal([]byte(raw), options) != nil || options.Challenge == "" {
		return nil, nil, Fail("credential", expired)
	}
	party, err := c.relyingParty()
	return options, party, err
}

// passkey is a row of the table passkeys.
type passkey struct {
	id, user int64
	stored   *apiwrite.Map
}

func text(m *apiwrite.Map, name string) string {
	value, _ := m.Get(name).(string)
	return value
}

// verifyPasskey checks the answer of an authenticator. user is nil for a login.
func (c *Context) verifyPasskey(user *User) (int64, error) {
	raw, err := c.credential(apiwrite.F("remember", "boolean"))
	if err != nil {
		return 0, err
	}
	answer, wrong := protocol.ParseCredentialRequestResponseBytes(raw)
	if wrong != nil {
		// The answer for a new passkey has the right format, but it proves nothing here.
		if _, err := protocol.ParseCredentialCreationResponseBytes(raw); err != nil {
			return 0, Fail("credential", "Invalid credential format.")
		}
	}
	options, party, err := c.pullOptions(verificationOptions, "Passkey verification session expired. Please try again.")
	if err != nil {
		return 0, err
	}
	if wrong != nil {
		return 0, Fail("credential", passkeyBroken)
	}
	var key passkey
	err = c.App.Write.InTx(c, func(u *apiwrite.Unit) error {
		var stored []byte
		err := u.Tx.QueryRowContext(u.Ctx, `SELECT id,user_id,credential FROM passkeys WHERE credential_id=$1 FOR UPDATE`, base64URL.EncodeToString(answer.RawID)).Scan(&key.id, &key.user, &stored)
		if errors.Is(err, sql.ErrNoRows) || err == nil && user != nil && user.ID != key.user {
			return Fail("credential", passkeyUnknown)
		}
		if err != nil {
			return err
		}
		decoded, err := apiwrite.Decode(stored)
		if err != nil {
			return err
		}
		var ok bool
		if key.stored, ok = decoded.(*apiwrite.Map); !ok {
			return errors.New("the stored passkey is not valid")
		}
		if err := key.check(answer, options, party); err != nil {
			return err
		}
		if raw, err = apiwrite.Encode(key.stored); err != nil {
			return err
		}
		now := c.App.timestamp()
		_, err = u.Tx.ExecContext(u.Ctx, `UPDATE passkeys SET credential=$2::json,last_used_at=$3,updated_at=$3 WHERE id=$1`, key.id, string(raw), now)
		return err
	})
	return key.user, err
}

// check verifies the answer against the stored credential and moves its counter.
func (k *passkey) check(answer *protocol.ParsedCredentialAssertionData, options *passkeyOptions, party *relyingParty) error {
	refused := func(reason string) error {
		logError("verify a passkey", errors.New(reason))
		return Fail("credential", passkeyBroken)
	}
	allowed := len(options.Allowed) == 0
	for _, item := range options.Allowed {
		allowed = allowed || item.ID == base64URL.EncodeToString(answer.RawID)
	}
	if !allowed {
		return refused("the credential was not asked for")
	}
	handle, err := base64URL.DecodeString(strings.TrimRight(text(k.stored, "userHandle"), "="))
	if err != nil || len(answer.Response.UserHandle) > 0 && !hmac.Equal(handle, answer.Response.UserHandle) {
		return Fail("credential", "This passkey can no longer be used. Please remove it from your account and register a new one.")
	}
	public, err := base64URL.DecodeString(strings.TrimRight(text(k.stored, "credentialPublicKey"), "="))
	if err != nil {
		return refused("the stored key is not valid")
	}
	if options.RPID != party.id {
		return refused("the options belong to another domain")
	}
	if err := answer.Verify(options.Challenge, party.id, "", party.origins, nil, nil, protocol.TopOriginExplicitVerificationMode, false, true, true, public, protocol.SignaturePolicy{}); err != nil {
		return refused(err.Error())
	}
	data := answer.Response.AuthenticatorData
	eligible, backedUp := data.Flags.HasBackupEligible(), data.Flags.HasBackupState()
	if backedUp && !eligible {
		return refused("a backup of a key that has no backups")
	}
	if before, ok := k.stored.Get("backupEligible").(bool); ok && before != eligible {
		return refused("the key changed whether it can have backups")
	}
	// An authenticator without a counter always sends 0. A counter that does not grow can be a copy of the key.
	counter, _ := k.stored.Get("counter").(int64)
	if received := int64(data.Counter); (received != 0 || counter != 0) && received <= counter {
		return refused("the counter did not grow")
	}
	k.stored.Set("counter", int64(data.Counter))
	k.stored.Set("backupEligible", eligible)
	k.stored.Set("backupStatus", backedUp)
	k.stored.Set("uvInitialized", true)
	return nil
}

func (c *Context) passkeyRedirect() (*Response, error) {
	response := c.Intended()
	if !c.wantsJSON() {
		return response, nil
	}
	return c.JSON(http.StatusOK, map[string]string{"redirect": response.Header.Get("Location")})
}

// passkeyLogin needs no second factor: a passkey is something that the user has, and its use needs a PIN or a fingerprint.
func (c *Context) passkeyLogin() (*Response, error) {
	id, err := c.verifyPasskey(nil)
	if err != nil {
		return nil, err
	}
	user, err := loadUser(c, c.App.DB, "id=$1", id)
	if err != nil {
		return nil, err
	}
	c.auditLogin("auth.user.passkey_verified", "info", user)
	if err := c.login(user, c.Input.Bool("remember")); err != nil {
		return nil, err
	}
	return c.passkeyRedirect()
}

func (c *Context) passkeyConfirm() (*Response, error) {
	if _, err := c.verifyPasskey(c.User); err != nil {
		return nil, err
	}
	c.auditLogin("auth.user.passkey_verified", "info", c.User)
	c.Session.Put("auth.password_confirmed_at", c.App.Now().Unix())
	return c.passkeyRedirect()
}

func (c *Context) storePasskey() (*Response, error) {
	raw, err := c.credential(apiwrite.F("name", "required|string|max:255"))
	if err != nil {
		return nil, err
	}
	created, err := protocol.ParseCredentialCreationResponseBytes(raw)
	// Coolify asks for no attestation, so it does not trust or read one.
	if err != nil || created.Response.AttestationObject.Format != string(protocol.AttestationFormatNone) {
		return nil, Fail("credential", "Invalid credential format.")
	}
	expired := "Passkey registration session expired. Please try again."
	options, party, err := c.pullOptions(registrationOptions, expired)
	if err != nil {
		return nil, err
	}
	handle := base64URL.EncodeToString([]byte(c.App.userHandle(c.User.ID)))
	if options.User.ID != handle || options.RP.ID != party.id {
		return nil, Fail("credential", expired)
	}
	data := created.Response.AttestationObject.AuthData
	_, err = created.Verify(options.Challenge, party.id, party.origins, nil, nil, protocol.TopOriginExplicitVerificationMode, false, true, true, nil, passkeyAlgorithms, protocol.AttestationPolicy{}, protocol.SignaturePolicy{})
	if err == nil && data.Flags.HasBackupState() && !data.Flags.HasBackupEligible() {
		err = errors.New("a backup of a key that has no backups")
	}
	if err != nil {
		logError("register a passkey", err)
		return nil, Fail("credential", passkeyUnregistrable)
	}
	transports := []any{}
	for _, transport := range created.Response.Transports {
		transports = append(transports, string(transport))
	}
	id := base64URL.EncodeToString(data.AttData.CredentialID)
	record, err := apiwrite.Encode(apiwrite.M("publicKeyCredentialId", id, "type", "public-key", "transports", transports, "attestationType", "none", "trustPath", apiwrite.M(),
		"aaguid", formatAAGUID(data.AttData.AAGUID), "credentialPublicKey", base64URL.EncodeToString(data.AttData.CredentialPublicKey), "userHandle", handle, "counter", int64(data.Counter),
		"backupEligible", data.Flags.HasBackupEligible(), "backupStatus", data.Flags.HasBackupState(), "uvInitialized", true))
	if err != nil {
		return nil, err
	}
	name := c.Input.String("name")
	var row int64
	err = c.App.DB.QueryRowContext(c, `INSERT INTO passkeys(user_id,name,credential_id,credential,created_at,updated_at) SELECT $1::bigint,$2::text,$3::text,$4::json,$5::timestamp,$5::timestamp
 WHERE NOT EXISTS(SELECT 1 FROM passkeys WHERE credential_id=$3::text) ON CONFLICT(credential_id) DO NOTHING RETURNING id`,
		c.User.ID, name, id, string(record), c.App.timestamp()).Scan(&row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, Fail("credential", "Unable to register this passkey.")
	}
	if err != nil {
		return nil, err
	}
	c.auditLogin("auth.user.passkey_registered", "info", c.User)
	if c.wantsJSON() {
		return c.JSON(http.StatusOK, inertia.P("status", "passkey-registered", "id", strconv.FormatInt(row, 10), "name", name))
	}
	c.Session.Flash("status", "passkey-registered")
	return c.Back(), nil
}

func formatAAGUID(raw []byte) string {
	if len(raw) != 16 {
		return unknownAuthenticator
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:])
}

func missingPasskey(id string) error {
	return &Abort{Status: http.StatusNotFound, Message: `No query results for model [Laravel\Passkeys\Passkey] ` + id}
}

// passkeyOwner is the user of the passkey in the address.
func (c *Context) passkeyOwner() (id, owner int64, err error) {
	id, err = strconv.ParseInt(c.Params["passkey"], 10, 64)
	if err == nil {
		err = c.App.DB.QueryRowContext(c, `SELECT user_id FROM passkeys WHERE id=$1`, id).Scan(&owner)
	}
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, strconv.ErrSyntax) || errors.Is(err, strconv.ErrRange) {
		err = missingPasskey(c.Params["passkey"])
	}
	return id, owner, err
}

func (c *Context) destroyPasskey() (*Response, error) {
	id, owner, err := c.passkeyOwner()
	if err != nil {
		return nil, err
	}
	if owner != c.User.ID {
		return nil, &Abort{Status: http.StatusForbidden}
	}
	if err := c.deletePasskey(id); err != nil {
		return nil, err
	}
	if c.wantsJSON() {
		return c.JSON(http.StatusOK, map[string]string{"status": "passkey-deleted"})
	}
	c.Session.Flash("status", "passkey-deleted")
	return c.Back(), nil
}

func (c *Context) deletePasskey(id int64) error {
	if _, err := c.App.DB.ExecContext(c, `DELETE FROM passkeys WHERE id=$1 AND user_id=$2`, id, c.User.ID); err != nil {
		return err
	}
	c.auditLogin("auth.user.passkey_deleted", "info", c.User)
	return nil
}

// ownPasskey is ManageUserPasskey: 404 while passkeys are off, and for a passkey of another user.
func (c *Context) ownPasskey(given string) (int64, error) {
	settings, err := c.Settings()
	if err != nil {
		return 0, err
	}
	id, wrong := strconv.ParseInt(given, 10, 64)
	if !settings.Passkeys || wrong != nil {
		return 0, NotFound
	}
	var found bool
	if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM passkeys WHERE id=$1 AND user_id=$2)`, id, c.User.ID).Scan(&found); err != nil {
		return 0, err
	}
	if !found {
		return 0, missingPasskey(given)
	}
	return id, nil
}

// removePasskey is the delete dialog of the profile page.
func (c *Context) removePasskey() (*Response, error) {
	id, err := c.ownPasskey(c.Params["passkeyId"])
	if err != nil {
		return nil, err
	}
	message, _, err := c.AskPassword(c.Input["password"], true)
	if err != nil {
		return nil, err
	}
	if message != "" {
		return c.WrongPassword(message)
	}
	if err := c.deletePasskey(id); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "success", "title", "Success", "description", "Passkey deleted.")))
}

// RenamePasskey changes the name of a passkey of the user. A wrong name gives an *Invalid with the field "name".
func (c *Context) RenamePasskey(passkey string, name any) error {
	id, err := c.ownPasskey(passkey)
	if err != nil {
		return err
	}
	if text, ok := name.(string); ok {
		name = websession.Trim(text)
	}
	if errs := (apiwrite.Input{Map: apiwrite.M("name", toWrite(name))}).Validate(nil, apiwrite.F("name", "required|string|max:255")); errs.Any() {
		return Errors(errs)
	}
	_, err = c.App.DB.ExecContext(c, `UPDATE passkeys SET name=$2,updated_at=$3 WHERE id=$1 AND name<>$2`, id, name, c.App.timestamp())
	return err
}

// Passkey is a passkey in the list of the profile page.
type Passkey struct {
	ID int64
	// Authenticator is the product that has the key, or "Passkey".
	Name, Authenticator string
	Added               time.Time
	LastUsed            *time.Time
}

const unknownAuthenticator = "00000000-0000-0000-0000-000000000000"

//go:embed data/authenticators.json
var authenticators []byte

// authenticatorNames is the list of laravel/passkeys, from github.com/passkeydeveloper/passkey-authenticator-aaguids.
var authenticatorNames = sync.OnceValue(func() (names map[string]string) {
	if err := json.Unmarshal(authenticators, &names); err != nil {
		panic(err)
	}
	return names
})

// Passkeys lists the passkeys of the user, the newest first.
func (c *Context) Passkeys() ([]Passkey, error) {
	rows, err := c.App.DB.QueryContext(c, `SELECT id,name,COALESCE(credential->>'aaguid',''),created_at,last_used_at FROM passkeys WHERE user_id=$1 ORDER BY created_at DESC`, c.User.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Passkey
	for rows.Next() {
		var p Passkey
		var product string
		var added sql.NullTime
		if err := rows.Scan(&p.ID, &p.Name, &product, &added, &p.LastUsed); err != nil {
			return nil, err
		}
		p.Added, p.Authenticator = added.Time, "Passkey"
		if name := authenticatorNames()[product]; name != "" && product != unknownAuthenticator {
			p.Authenticator = name
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
