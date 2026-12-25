package webaccount

import (
	"crypto/md5"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/pictures"
	"app/internal/webauth"
)

func registerProfile(app *webauth.App) {
	app.Handle("profile", func(c *webauth.Context) (*webauth.Response, error) { return profilePage(c, nil, "") })
	app.Handle("profile.update", renameUser)
	app.HandleUpload("profile.avatar.store", pictureLimit, storeUserPicture)
	app.Handle("profile.avatar.destroy", deleteUserPicture)
	app.Handle("profile.avatar", func(c *webauth.Context) (*webauth.Response, error) { return picture(c, "user", "avatar", c.User.ID) })
	app.Handle("profile.email.request", emailChange(requestEmail))
	app.Handle("profile.email.verify", emailChange(verifyEmail))
	app.Handle("profile.email.resend", emailChange(resendEmail))
	app.Handle("profile.email.cancel", emailChange(cancelEmail))
	app.Handle("profile.password.update", changePassword)
	app.Handle("profile.passkeys.registered", passkeyAdded)
	app.Handle("profile.passkeys.rename", renamePasskey)
	app.Handle("profile.destroy", deleteAccount)
}

// authenticators are the names in laravel/passkeys/resources/aaguids.php.
var (
	//go:embed aaguids.json
	aaguids        []byte
	authenticators = sync.OnceValue(func() map[string]string {
		names := map[string]string{}
		if err := json.Unmarshal(aaguids, &names); err != nil {
			panic(err)
		}
		return names
	})
)

func passkeys(c *webauth.Context) (any, error) {
	enabled, available, err := c.PasskeysAvailable()
	if err != nil || !enabled {
		return nil, err
	}
	items, now := []inertia.Props{}, c.App.Now()
	err = scan(c, `SELECT id,name,credential->>'aaguid',created_at,last_used_at FROM passkeys WHERE user_id=$1 ORDER BY created_at DESC`, func(rows *sql.Rows) error {
		var id int64
		var name string
		var aaguid *string
		var created time.Time
		var used *time.Time
		if err := rows.Scan(&id, &name, &aaguid, &created, &used); err != nil {
			return err
		}
		authenticator := "Passkey"
		if aaguid != nil && authenticators()[*aaguid] != "" {
			authenticator = authenticators()[*aaguid]
		}
		var last any
		if used != nil {
			last = phptime.Ago(*used, now)
		}
		items = append(items, inertia.P("id", id, "name", name, "authenticator", authenticator, "added", phptime.Ago(created, now), "lastUsed", last))
		return nil
	}, c.User.ID)
	return inertia.P("available", available, "showForm", c.Session.String("status") == "passkey-add", "addUrl", c.Path("profile.passkeys.confirm"), "items", items), err
}

func twoFactor(c *webauth.Context, confirmed bool) (inertia.Props, error) {
	var setup, codes any
	status := c.Session.String("status")
	if status == "two-factor-authentication-enabled" {
		if s, err := c.TwoFactorSetup(); err != nil {
			return nil, err
		} else if s != nil {
			setup = inertia.P("qrCodeSvg", s.SVG, "secret", s.Secret, "url", s.URL, "confirmUrl", c.Path("two-factor.confirm"))
		}
	}
	if confirmed && (status == "two-factor-authentication-confirmed" || status == "recovery-codes-generated") {
		list, err := c.RecoveryCodes()
		if err != nil {
			return nil, err
		}
		codes = list
	}
	return inertia.P("confirmed", confirmed, "setup", setup, "recoveryCodes", codes), nil
}

// codeLifetime is constants.email_change.verification_code_expiry_minutes.
const codeLifetime = 10 * time.Minute

type pendingEmail struct {
	address, code *string
	expires       *time.Time
}

// open is User::hasEmailChangeRequest().
func (p pendingEmail) open(now time.Time) bool {
	return p.address != nil && p.code != nil && p.expires != nil && now.Before(*p.expires)
}

// profilePage shows the email dialog that an email step leaves open: "verification", "closed", or "" for the usual one.
func profilePage(c *webauth.Context, failed inertia.Props, dialog string) (*webauth.Response, error) {
	var picture webauth.Image
	var updated sql.NullTime
	var confirmed bool
	var provider *string
	var pending pendingEmail
	name, email := "", ""
	err := c.App.DB.QueryRowContext(c, `SELECT name,email,COALESCE(avatar_path,''),COALESCE(avatar_storage_type,''),avatar_s3_storage_id,updated_at,two_factor_confirmed_at IS NOT NULL,
 pending_email,email_change_code,email_change_code_expires_at,(SELECT provider FROM oauth_identities WHERE user_id=users.id ORDER BY id DESC LIMIT 1) FROM users WHERE id=$1`, c.User.ID).
		Scan(&name, &email, &picture.Path, &picture.Storage, &picture.StorageID, &updated, &confirmed, &pending.address, &pending.code, &pending.expires, &provider)
	if err != nil {
		return nil, err
	}
	picture.Version = updated.Time.Unix()
	avatar, err := c.ImageURL(picture, "profile.avatar")
	if err != nil {
		return nil, err
	}
	var label, change any
	if provider != nil {
		label = apiwrite.Headline(*provider)
		if *provider == "oidc" {
			label = "OIDC"
		}
	} else {
		open := pending.open(c.App.Now())
		var address any
		if open {
			address = *pending.address
		}
		change = inertia.P("pendingEmail", address, "showVerification", dialog == "" && open || dialog == "verification", "expiryMinutes", int(codeLifetime/time.Minute))
	}
	second, err := twoFactor(c, confirmed)
	if err != nil {
		return nil, err
	}
	keys, err := passkeys(c)
	if err != nil {
		return nil, err
	}
	var blocked, actions []string
	err = c.Write(func(u *apiwrite.Unit) (err error) {
		if blocked, err = accounts.Blockers(u, c.User.ID); err == nil {
			actions, err = accounts.Actions(u, c.User.ID)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	props := inertia.P("title", "Profile | Coolify", "profile", inertia.P("name", name, "email", email, "avatarUrl", avatar, "initial", asciiInitial(name, email)),
		"usesSso", provider != nil, "ssoProviderLabel", label, "emailChange", change, "twoFactor", second, "passkeys", keys,
		"accountDeletion", inertia.P("blockers", blocked, "actions", actions),
		"apiTokensUrl", c.Path("security.api-tokens"), "hasSessionErrors", c.Session.Has("errors"))
	if len(failed) > 0 {
		props = props.With("errors", failed)
	}
	return c.Render("Profile/Index", props)
}

// asciiInitial is initial() with strtoupper(), which keeps letters like é.
func asciiInitial(name, instead string) string {
	if name == "" || name == "0" {
		name = instead
	}
	for _, letter := range name {
		if 'a' <= letter && letter <= 'z' {
			letter += 'A' - 'a'
		}
		return string(letter)
	}
	return ""
}

// answerProfile is the page again, at the URL of the page that sent the form, with toasts.
func answerProfile(c *webauth.Context, toasts []inertia.Props, failed inertia.Props, dialog string) (*webauth.Response, error) {
	if len(toasts) > 0 {
		flash(c, toasts[0])
	}
	c.RenderAs(c.Path("profile"))
	return profilePage(c, failed, dialog)
}

func profileToast(c *webauth.Context, kind, text string) (*webauth.Response, error) {
	return answerProfile(c, []inertia.Props{toast(kind, text)}, nil, "")
}

func profileError(c *webauth.Context, err error) (*webauth.Response, error) {
	text, ok := errorText(c, err)
	if !ok {
		return nil, err
	}
	return profileToast(c, "error", text)
}

func lockUser(c *webauth.Context, u *apiwrite.Unit) (*apiwrite.Record, error) {
	user, err := u.Load("user", "id=$1", c.User.ID)
	if err == nil && user == nil {
		err = webauth.Missing("User")
	}
	return user, err
}

func userContext(c *webauth.Context, name string) *apiwrite.Map {
	return apiwrite.M("team_id", c.Team.ID, "resource", "user", "user_name", name)
}

func renameUser(c *webauth.Context) (*webauth.Response, error) {
	value := c.Form().Get("name")
	form := apiwrite.Input{Map: apiwrite.M("name", value)}
	if errs := form.Validate(nil, apiwrite.F("name", "required")); errs.Any() {
		return profileError(c, webauth.Errors(errs))
	}
	name, ok := value.(string)
	if !ok {
		return profileToast(c, "error", "The name field must be a string.")
	}
	err := c.Write(func(u *apiwrite.Unit) error {
		user, err := lockUser(c, u)
		if err != nil {
			return err
		}
		if err := user.Set("name", name); err != nil {
			return err
		}
		if err := u.Save(user); err != nil {
			return err
		}
		context := userContext(c, name)
		context.Set("changed_fields", []any{"name"})
		return u.Audit("ui.user.profile_updated", context)
	})
	if err != nil {
		return profileError(c, err)
	}
	if err := c.RefreshUser(); err != nil {
		return nil, err
	}
	return profileToast(c, "success", "Profile updated.")
}

func storeUserPicture(c *webauth.Context) (*webauth.Response, error) {
	contents, errs, err := pictures.Check("avatar", upload(c, "avatar"))
	if err == nil && errs.Any() {
		err = webauth.Errors(errs)
	}
	if err == nil {
		err = c.Write(func(u *apiwrite.Unit) error {
			user, err := lockUser(c, u)
			if err != nil {
				return err
			}
			return pictures.Store(u, user, "avatar", "avatars/"+strconv.FormatInt(c.User.ID, 10)+"/avatar.jpg", "profile picture", contents)
		})
	}
	if err != nil {
		return profileError(c, err)
	}
	if err := c.RefreshUser(); err != nil {
		return nil, err
	}
	return profileToast(c, "success", "Profile picture updated.")
}

func deleteUserPicture(c *webauth.Context) (*webauth.Response, error) {
	err := c.Write(func(u *apiwrite.Unit) error {
		user, err := lockUser(c, u)
		if err != nil {
			return err
		}
		return pictures.Delete(u, user, "avatar", false)
	})
	if err != nil {
		return profileError(c, err)
	}
	if err := c.RefreshUser(); err != nil {
		return nil, err
	}
	return profileToast(c, "success", "Profile picture removed.")
}

// step is the outcome of a step of an email change.
type step struct {
	kind, text, dialog string
	changed            bool
}

func emailChange(run func(*webauth.Context) (step, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		outcome, err := run(c)
		if err != nil {
			return profileError(c, err)
		}
		if outcome.changed {
			c.Flash("closeEmailDialog", true)
		}
		return answerProfile(c, []inertia.Props{toast(outcome.kind, outcome.text)}, nil, outcome.dialog)
	}
}

func usesSSO(c *webauth.Context) (step, bool, error) {
	var on bool
	err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM oauth_identities WHERE user_id=$1)`, c.User.ID).Scan(&on)
	return step{kind: "error", text: "Email addresses managed by SSO cannot be changed in Coolify.", dialog: "closed"}, on, err
}

func requestEmail(c *webauth.Context) (step, error) {
	if refused, on, err := usesSSO(c); err != nil || on {
		return refused, err
	}
	settings, err := c.Settings()
	if err != nil {
		return step{}, err
	}
	if !settings.Mail && !c.Cloud() {
		return step{kind: "error", text: "Email functionality is not configured. Please contact your administrator."}, nil
	}
	form := apiwrite.Input{Map: apiwrite.M("new_email", c.Form().Get("new_email"))}
	if errs := form.Validate(nil, apiwrite.F("new_email", "required|email")); errs.Any() {
		return step{}, webauth.Errors(errs)
	}
	var taken bool
	if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM users WHERE email=$1)`, form.Text("new_email")).Scan(&taken); err != nil {
		return step{}, err
	}
	if taken {
		return step{}, webauth.Fail("new_email", "The new email has already been taken.")
	}
	address := asciiLower(form.Text("new_email"))
	if c.App.Env != "local" {
		if allowed, wait, err := c.Limit("email-change:user:"+strconv.FormatInt(c.User.ID, 10), 1, 120); err != nil {
			return step{}, err
		} else if !allowed {
			return step{kind: "error", text: "Too many requests. Please wait " + strconv.FormatInt(wait, 10) + " seconds before trying again."}, nil
		}
		if refused, on, err := limitAddress(c, address); err != nil || on {
			return refused, err
		}
		if allowed, _, err := c.Limit("email-change:ip:"+c.ClientIP(), 5, 3600); err != nil {
			return step{}, err
		} else if !allowed {
			return step{kind: "error", text: "Too many requests from your IP address. Please try again later."}, nil
		}
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		if err := sendCode(c, u, address); err != nil {
			return err
		}
		return u.Audit("ui.user.email_change_requested", userContext(c, c.User.Name))
	})
	return step{kind: "success", text: "Verification code sent to " + address, dialog: "verification"}, err
}

func limitAddress(c *webauth.Context, address string) (step, bool, error) {
	allowed, _, err := c.Limit(fmt.Sprintf("email-change:email:%x", md5.Sum([]byte(asciiLower(address)))), 3, 3600)
	return step{kind: "error", text: "This email address has received too many verification requests. Please try again later."}, !allowed, err
}

// sendCode is User::requestEmailChange().
func sendCode(c *webauth.Context, u *apiwrite.Unit, address string) error {
	number, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return err
	}
	user, err := lockUser(c, u)
	if err != nil {
		return err
	}
	code, expires := fmt.Sprintf("%06d", number), u.Now().Add(codeLifetime).UTC()
	if err := user.Set("pending_email", address); err != nil {
		return err
	}
	user.SetRaw("email_change_code", code)
	user.SetRaw("email_change_code_expires_at", expires.Format(time.DateTime))
	if err := u.Save(user); err != nil {
		return err
	}
	model := handoff.Model("User", user.ID())
	u.Dispatch(handoff.Job{Class: `App\Notifications\TransactionalEmails\EmailChangeVerification`, Args: handoff.Args{
		"notifiable": model, "user": model, "verificationCode": code, "newEmail": address, "expiresAt": expires.Format("2006-01-02T15:04:05.000000Z07:00")}})
	return nil
}

func readPending(u *apiwrite.Unit, user int64) (p pendingEmail, err error) {
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT pending_email,email_change_code,email_change_code_expires_at FROM users WHERE id=$1 FOR UPDATE`, user).Scan(&p.address, &p.code, &p.expires)
	return p, err
}

func verifyEmail(c *webauth.Context) (step, error) {
	if refused, on, err := usesSSO(c); err != nil || on {
		return refused, err
	}
	form := apiwrite.Input{Map: apiwrite.M("email_verification_code", c.Form().Get("email_verification_code"))}
	if errs := form.Validate(nil, apiwrite.F("email_verification_code", "required|string|size:6")); errs.Any() {
		return step{}, webauth.Errors(errs)
	}
	key := "email-verify:user:" + strconv.FormatInt(c.User.ID, 10)
	if c.App.Env != "local" {
		if allowed, wait, err := c.Limit(key, 5, 600); err != nil {
			return step{}, err
		} else if !allowed {
			return step{kind: "error", text: fmt.Sprintf("Too many verification attempts. Please wait %d minutes before trying again.", (wait+59)/60)}, nil
		}
	}
	const wrong = refusal("Invalid or expired verification code.")
	plan, err := c.Plan()
	if err != nil {
		return step{}, err
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		pending, err := readPending(u, c.User.ID)
		if err != nil {
			return err
		}
		if pending.code == nil || *pending.code != form.Text("email_verification_code") || pending.expires == nil || !u.Now().Before(*pending.expires) || pending.address == nil {
			return wrong
		}
		if err := clearPending(c, u, *pending.address); err != nil {
			return err
		}
		if plan.ID != 0 {
			u.Dispatch(handoff.Job{Class: `App\Jobs\UpdateStripeCustomerEmailJob`, Args: handoff.Args{
				"team": handoff.Model("Team", c.Team.ID), "userId": c.User.ID, "newEmail": *pending.address, "oldEmail": c.User.Email}})
		}
		return u.Audit("ui.user.email_changed", userContext(c, c.User.Name))
	})
	if err != nil {
		return step{}, err
	}
	if c.App.Env != "local" {
		if err := c.ClearLimit(key); err != nil {
			return step{}, err
		}
	}
	if err := c.RefreshUser(); err != nil {
		return step{}, err
	}
	return step{kind: "success", text: "Email address updated successfully.", dialog: "closed", changed: true}, nil
}

// clearPending ends the email change. The user gets the new address, unless it is empty.
func clearPending(c *webauth.Context, u *apiwrite.Unit, address string) error {
	user, err := lockUser(c, u)
	if err != nil {
		return err
	}
	if address != "" {
		if err := user.Set("email", address); err != nil {
			return err
		}
	}
	for _, field := range []string{"pending_email", "email_change_code", "email_change_code_expires_at"} {
		user.SetRaw(field, nil)
	}
	return u.Save(user)
}

func resendEmail(c *webauth.Context) (step, error) {
	if refused, on, err := usesSSO(c); err != nil || on {
		return refused, err
	}
	var pending pendingEmail
	err := c.App.DB.QueryRowContext(c, `SELECT pending_email,email_change_code,email_change_code_expires_at FROM users WHERE id=$1`, c.User.ID).Scan(&pending.address, &pending.code, &pending.expires)
	if err != nil {
		return step{}, err
	}
	now := c.App.Now()
	if !pending.open(now) {
		return step{kind: "error", text: "No pending email change request."}, nil
	}
	if age := now.Sub(pending.expires.Add(-codeLifetime)).Minutes(); age < codeLifetime.Minutes()/2 {
		return step{kind: "error", text: fmt.Sprintf("Please wait %.0f more minutes before requesting a new code.", math.Ceil(codeLifetime.Minutes()/2-age))}, nil
	}
	if c.App.Env != "local" {
		if refused, on, err := limitAddress(c, *pending.address); err != nil || on {
			return refused, err
		}
	}
	err = c.Write(func(u *apiwrite.Unit) error { return sendCode(c, u, *pending.address) })
	return step{kind: "success", text: "New verification code sent to " + *pending.address}, err
}

func cancelEmail(c *webauth.Context) (step, error) {
	err := c.Write(func(u *apiwrite.Unit) error { return clearPending(c, u, "") })
	return step{kind: "success", text: "Email change request cancelled.", dialog: "closed"}, err
}

func changePassword(c *webauth.Context) (*webauth.Response, error) {
	user := c.User
	message, err := c.ChangeOwnPassword(c.Input["current_password"], c.Input["new_password"], c.Input["new_password_confirmation"])
	if err != nil {
		return profileError(c, err)
	}
	if message != "" {
		return profileToast(c, "error", message)
	}
	// The sessions of the user are over, but this answer still shows the user. It has no team.
	c.User, c.Team = user, nil
	c.Flash("reloadWindow", true)
	return profileToast(c, "success", "Password updated.")
}

func withPasskeys(c *webauth.Context) error {
	enabled, _, err := c.PasskeysAvailable()
	if err == nil && !enabled {
		return webauth.NotFound
	}
	return err
}

func passkeyAdded(c *webauth.Context) (*webauth.Response, error) {
	if err := withPasskeys(c); err != nil {
		return nil, err
	}
	return profileToast(c, "success", "Passkey added.")
}

func renamePasskey(c *webauth.Context) (*webauth.Response, error) {
	if err := withPasskeys(c); err != nil {
		return nil, err
	}
	id, err := strconv.ParseInt(c.Params["passkeyId"], 10, 64)
	owned := false
	if err == nil {
		err = c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM passkeys WHERE id=$1 AND user_id=$2)`, id, c.User.ID).Scan(&owned)
	}
	if err != nil {
		return nil, err
	}
	if !owned {
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: `No query results for model [Laravel\Passkeys\Passkey] ` + strconv.FormatInt(id, 10)}
	}
	value := c.Form().Get("name")
	if text, ok := value.(string); ok {
		value = strings.Trim(text, " \t\n\r\x00\x0b")
	}
	form := apiwrite.Input{Map: apiwrite.M("name", value)}
	if errs := form.Validate(nil, apiwrite.F("name", "required|string|max:255")); errs.Any() {
		return answerProfile(c, nil, inertia.P("passkeyName", errs.FirstOf("name")), "")
	}
	if _, err := c.App.DB.ExecContext(c, `UPDATE passkeys SET name=$3,updated_at=$4::timestamp WHERE id=$1 AND user_id=$2 AND name<>$3`, id, c.User.ID, form.Text("name"),
		c.App.Now().UTC().Format(time.DateTime)); err != nil {
		return nil, err
	}
	return profileToast(c, "success", "Passkey renamed.")
}

func deleteAccount(c *webauth.Context) (*webauth.Response, error) {
	if c.Cloud() {
		return webauth.Unported("the subscriptions of a deleted account"), nil
	}
	if message, _, err := c.AskPassword(c.Input["password"], true); err != nil {
		return nil, err
	} else if message != "" {
		return c.WrongPassword(message)
	}
	var teamPurged bool
	err := c.Write(func(u *apiwrite.Unit) (err error) {
		teamPurged, err = accounts.DeleteOwn(u, c.User.ID, c.Team.ID)
		return err
	})
	if reasons := accounts.Refusal(""); errors.As(err, &reasons) {
		return c.JSON(http.StatusInternalServerError, inertia.P("message", reasons.Error()))
	}
	if err != nil {
		return nil, err
	}
	if teamPurged {
		c.Team = nil
		c.Session.Forget("currentTeam")
	}
	if err := c.SignOut(); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("login")))
}
