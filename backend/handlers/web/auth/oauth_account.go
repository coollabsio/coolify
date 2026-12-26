package auth

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// oauthIdentity is the key of an account at a provider.
type oauthIdentity struct{ provider, issuer, subject string }

// oauthResult is what the transaction of a sign-in did.
type oauthResult struct {
	user            int64
	created, linked bool
	handover        *webauth.RemovedAccess
	auditTeam       any
}

// signInWith is OauthLoginService::login().
func signInWith(c *webauth.Context, p *oauthProvider, profile *oauthProfile) (*webauth.User, error) {
	email := webauth.AsciiLower(strings.Trim(apiwrite.String(profile.email), " \t\n\r\x00\x0b"))
	if !webauth.ValidEmail(email) {
		return nil, denyOAuth("OAuth provider did not return a valid email address")
	}
	identity, err := p.identity(profile)
	if err != nil {
		return nil, err
	}
	var done *oauthResult
	for range 2 {
		err = c.App.Write.InTx(c, func(u *apiwrite.Unit) (err error) {
			done, err = resolveIdentity(c, u, p, profile, identity, email)
			return err
		})
		// Another request created the same identity. The second try finds it.
		if !apiwrite.IsUniqueViolation(err) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	user, err := webauth.LoadUser(c, c.App.DB, "id=$1", done.user)
	if err != nil {
		return nil, err
	}
	about := func(more ...any) *apiwrite.Map {
		return apiwrite.M(append([]any{"team_id", done.auditTeam, "resource", "user", "user_name", user.Name, "actor_id", user.ID, "actor_name", user.Name, "actor_email", user.Email}, more...)...)
	}
	if done.handover != nil {
		if err := finishHandover(c, done.handover); err != nil {
			return nil, err
		}
		if err := c.App.Sessions.DestroyUser(c, user.ID); err != nil {
			return nil, err
		}
	}
	if done.created {
		c.Audit("auth.user.registered", "info", about("provider", p.name, "via", "oauth"))
	}
	if done.linked {
		c.Audit("auth.user.oauth_identity_linked", "info", about("provider", p.name, "issuer", identity.issuer))
	}
	if len(user.TeamsTemp) == 0 {
		if err := c.RecreatePersonalTeam(user); err != nil {
			return nil, err
		}
	}
	var team any
	if current := user.ResolveStoredTeam(); current != nil {
		team = current.ID
		c.Session.SetTeamID(current.ID)
	} else {
		c.Session.Forget("currentTeam")
	}
	if user.NeedsCode() {
		if err := c.Leave(); err != nil {
			return nil, err
		}
		c.Challenge(user, false)
		return user, nil
	}
	if err := c.Login(user, false); err != nil {
		return nil, err
	}
	done.auditTeam = team
	c.Audit("auth.user.oauth_login_succeeded", "info", about("provider", p.name))
	return user, nil
}

// identity checks who the provider says that the user is.
func (p *oauthProvider) identity(profile *oauthProfile) (oauthIdentity, error) {
	if p.name == "oidc" {
		if profile.issuer == "" || profile.subject == "" {
			return oauthIdentity{}, denyOAuth("OIDC provider did not return issuer and subject claims")
		}
		if p.verified.Bool && !profile.verified {
			return oauthIdentity{}, refuseOAuth("OIDC provider did not verify the email address", oauthUnverified)
		}
		return oauthIdentity{"oidc", profile.issuer, profile.subject}, nil
	}
	subject := ""
	switch id := profile.id.(type) {
	case string:
		subject = id
	case int64:
		subject = strconv.FormatInt(id, 10)
	}
	if !phpvalue.Filled(subject) {
		return oauthIdentity{}, denyOAuth("OAuth provider did not return a valid user ID")
	}
	if p.name == "google" && !inWorkspace(p.tenant.String, profile.raw.Get("hd")) {
		return oauthIdentity{}, denyOAuth("Google account is not in the configured Workspace")
	}
	issuer := p.issuer()
	if issuer == "" {
		return oauthIdentity{}, denyOAuth("OAuth provider instance is not configured")
	}
	return oauthIdentity{p.name, issuer, subject}, nil
}

func inWorkspace(configured string, claim any) bool {
	configured = webauth.AsciiLower(phpvalue.Trim(configured))
	if configured == "" {
		return true
	}
	domain, _ := claim.(string)
	domain = webauth.AsciiLower(phpvalue.Trim(domain))
	return domain != "" && (configured == "*" || domain == configured)
}

// issuer is OauthIdentityIssuer: the same user id at another instance of a provider is another user.
func (p *oauthProvider) issuer() string {
	switch p.name {
	case "gitlab":
		if phpvalue.Trim(p.base.String) == "" {
			return "https://gitlab.com"
		}
		return normalizeBaseURL(p.base.String)
	case "authentik", "clerk", "zitadel":
		return normalizeBaseURL(p.base.String)
	case "azure":
		tenant := webauth.AsciiLower(phpvalue.Trim(p.tenant.String))
		if tenant == "" || slices.Contains([]string{"common", "organizations", "consumers"}, tenant) {
			return "azure"
		}
		return tenant
	}
	return p.name
}

func normalizeBaseURL(address string) string {
	address = phpvalue.Trim(address)
	if address == "" {
		return ""
	}
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, ok := phpvalue.ParseURL(address)
	if !ok || !phpvalue.Filled(u.Host) || !phpvalue.Filled(u.Scheme) {
		return ""
	}
	scheme, port := webauth.AsciiLower(u.Scheme), ""
	if u.Port != 0 && !(scheme == "https" && u.Port == 443) && !(scheme == "http" && u.Port == 80) {
		port = fmt.Sprintf(":%d", u.Port)
	}
	return scheme + "://" + webauth.AsciiLower(u.Host) + port + strings.TrimRight(u.Path, "/")
}

// provesEmail tells whether the provider checked that the user owns the address.
func (p *oauthProvider) provesEmail(profile *oauthProfile, email string) bool {
	switch p.name {
	case "oidc":
		return profile.verified
	case "github", "bitbucket":
		return true
	case "discord":
		return profile.raw.Get("verified") == true
	case "azure":
		return webauth.AsciiLower(apiwrite.String(profile.raw.Get("userPrincipalName"))) == email
	case "gitlab":
		return !apiwrite.Blank(profile.raw.Get("confirmed_at"))
	}
	return profile.raw.Get("email_verified") == true
}

// resolveIdentity finds the user of an identity, links the identity to the user with the same address, or creates a user.
func resolveIdentity(c *webauth.Context, u *apiwrite.Unit, p *oauthProvider, profile *oauthProfile, identity oauthIdentity, email string) (*oauthResult, error) {
	out := &oauthResult{}
	claims, err := apiwrite.Encode(profile.raw)
	if err != nil {
		return nil, err
	}
	now := c.App.Timestamp()
	rows, err := webauth.Ids(u, `UPDATE oauth_identities SET email=$4,raw_claims=$5::json,last_login_at=$6,updated_at=$6 WHERE provider=$1 AND issuer=$2 AND provider_user_id=$3 RETURNING user_id`,
		identity.provider, identity.issuer, identity.subject, email, string(claims), now)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		out.user = rows[0]
		return out, nil
	}
	user, err := webauth.LoadUser(c, u.Tx, "email=$1 FOR UPDATE", email)
	if err != nil {
		return nil, err
	}
	var before, invited, verified, neverUsed, hasIdentity bool
	if user != nil {
		if err := u.Tx.QueryRowContext(u.Ctx, `SELECT COALESCE(created_before_oauth_identities,false),COALESCE(created_by_invitation,false),email_verified_at IS NOT NULL,
 email_verified_at IS NULL AND COALESCE(force_password_reset,false) AND NOT EXISTS(SELECT 1 FROM team_user m JOIN teams t ON t.id=m.team_id WHERE m.user_id=users.id
 AND (NOT t.personal_team OR EXISTS(SELECT 1 FROM team_user o WHERE o.team_id=t.id AND o.user_id<>users.id))),
 EXISTS(SELECT 1 FROM oauth_identities i WHERE i.user_id=users.id) FROM users WHERE id=$1`, user.ID).Scan(&before, &invited, &verified, &neverUsed, &hasIdentity); err != nil {
			return nil, err
		}
	}
	proven := p.provesEmail(profile, email)
	needsProof := !p.verified.Valid || p.verified.Bool
	if user != nil {
		// Only the owner of the address may take over an account. A user from before the identities has no other way in.
		needsProof = p.name == "oidc" || !before || user.PasswordTemp != ""
	}
	switch {
	case needsProof && !proven && (p.name != "oidc" || user != nil):
		return nil, refuseOAuth("OAuth provider did not verify the email address", oauthUnverified)
	case hasIdentity:
		return nil, refuseOAuth("OAuth identity cannot be linked to this account", oauthAlreadyLinked)
	}
	if user != nil {
		out.user, out.linked = user.ID, true
		if invited && !neverUsed {
			return nil, refuseOAuth("OAuth identity cannot be linked to a used invitation account", oauthUsedInvitation)
		}
		if invited || user.ID != 0 && user.PasswordTemp != "" && !verified {
			// Somebody else can have made this account with the address of the user.
			if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE users SET password=NULL,force_password_reset=false,email_verified_at=$2,created_by_invitation=false,updated_at=$2 WHERE id=$1`, user.ID, now); err != nil {
				return nil, err
			}
			if out.handover, err = handOver(c, u, user.ID, "sso_identity_linked"); err != nil {
				return nil, err
			}
		}
		if team := user.ResolveStoredTeam(); team != nil {
			out.auditTeam = team.ID
		} else if len(user.TeamsTemp) > 0 {
			out.auditTeam = user.TeamsTemp[0].ID
		}
	} else {
		if err := provision(c, u, p, profile, email, out); err != nil {
			return nil, err
		}
	}
	if _, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO oauth_identities(user_id,provider,issuer,provider_user_id,email,raw_claims,last_login_at,created_at,updated_at)
 VALUES($1,$2,$3,$4,$5,$6::json,$7,$7,$7)`, out.user, identity.provider, identity.issuer, identity.subject, email, string(claims), now); err != nil {
		return nil, err
	}
	if before && p.name != "oidc" {
		_, err = u.Tx.ExecContext(u.Ctx, `UPDATE users SET created_before_oauth_identities=false,updated_at=$2 WHERE id=$1`, out.user, now)
	}
	return out, err
}

// provision creates the account of a new user, when the instance or the provider allows it.
func provision(c *webauth.Context, u *apiwrite.Unit, p *oauthProvider, profile *oauthProfile, email string, out *oauthResult) error {
	settings, err := c.Settings()
	if err != nil {
		return err
	}
	if !settings.Registration && !p.registers {
		return refuseOAuth("Registration is disabled", registrationClosed)
	}
	name := apiwrite.String(profile.name)
	if !apiwrite.Bool(profile.name) {
		name = email
	}
	users, err := u.Exists("users")
	if err != nil {
		return err
	}
	out.created = true
	if users && p.autoJoin {
		root, err := u.Exists("teams WHERE id=0")
		if err != nil {
			return err
		}
		if !root {
			return denyOAuth("Root team is not available for OAuth user provisioning")
		}
		hashed, err := webauth.HashPasswordTemp(webauth.UnusablePassword())
		if err != nil {
			return err
		}
		now := c.App.Timestamp()
		if err := u.Tx.QueryRowContext(u.Ctx, `INSERT INTO users(name,email,password,created_at,updated_at) VALUES($1,$2,$3,$4,$4) RETURNING id`, name, email, hashed, now).Scan(&out.user); err != nil {
			return err
		}
		out.auditTeam = int64(0)
		webauth.VerifyNewAccount(u, out.user)
		return webauth.Join(u, out.user, 0, "member", nil)
	}
	var team int64
	if out.user, team, err = c.CreateUser(u, name, email, webauth.UnusablePassword(), !users); err == nil {
		webauth.VerifyNewAccount(u, out.user)
	}
	out.auditTeam = team
	return err
}
