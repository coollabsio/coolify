package auth

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/websession"

	"go.laravel.com/hash"
)

const (
	invitationRevoked = "Invitation has expired or been revoked."
	invitationExpires = 3 * 24 * time.Hour
)

type invitation struct {
	id, team                     int64
	uuid, email, role, link, via string
	access                       []byte
	created                      time.Time
	teamName                     string
	alreadyMember, withToken     bool
}

func loadInvitations(a *webauth.App, ctx context.Context, db webauth.Queryer, where string, args ...any) ([]*invitation, error) {
	rows, err := db.QueryContext(ctx, `SELECT i.id,i.team_id,i.uuid,i.email,i.role,i.link,i.via,i.access,i.created_at,t.name FROM team_invitations i JOIN teams t ON t.id=i.team_id WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*invitation
	for rows.Next() {
		i := &invitation{}
		var created sql.NullTime
		if err := rows.Scan(&i.id, &i.team, &i.uuid, &i.email, &i.role, &i.link, &i.via, &i.access, &created, &i.teamName); err != nil {
			return nil, err
		}
		i.created = created.Time
		out = append(out, i)
	}
	return out, rows.Err()
}

func expired(a *webauth.App, i *invitation) bool { return a.Now().Sub(i.created) > invitationExpires }

// matches tells whether the invitation sent a link with this token.
func matches(a *webauth.App, i *invitation, token string) bool {
	link, err := cryptreader.String(a.Crypt, i.link)
	if err != nil {
		return false
	}
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	stored, _ := websession.ParseQuery(u.RawQuery)["token"].(string)
	return stored != "" && webauth.Same(stored, token)
}

// join adds the user to the team of the invitation. Grants apply only to the member role.
func (i *invitation) join(u *apiwrite.Unit, user int64) error {
	var access any
	if i.role == "member" && len(i.access) > 0 {
		access = string(i.access)
	}
	return webauth.Join(u, user, i.team, i.role, access)
}

func (i *invitation) auditAccepted(c *webauth.Context, user *webauth.User) {
	c.Audit("ui.team_invitation.accepted", "info", apiwrite.M("team_id", i.team, "invitation_uuid", i.uuid, "invitation_email", i.email, "role", i.role, "via", i.via,
		"already_member", i.alreadyMember, "member_id", user.ID, "member_name", user.Name, "actor_id", user.ID, "actor_name", user.Name, "actor_email", user.Email))
}

// magicLink finds the account and the invitation of the token in an emailed link. It returns nil for a token that is
// not valid anymore.
func magicLink(c *webauth.Context, db webauth.Queryer, token, lock string) (*webauth.User, *invitation, error) {
	if token == "" {
		return nil, nil, nil
	}
	text, err := c.App.Crypt.DecryptString(token)
	if err != nil {
		return nil, nil, nil
	}
	parts := strings.SplitN(text, "@@@", 3)
	if len(parts) < 2 {
		return nil, nil, nil
	}
	email, password := strings.ToLower(parts[0]), parts[len(parts)-1]
	user, err := webauth.LoadUser(c, db, "email=$1", email)
	if err != nil || user == nil {
		return nil, nil, err
	}
	where, args := "i.email=$1", []any{email}
	if len(parts) == 3 && parts[1] != "" {
		where, args = where+" AND i.uuid=$2", append(args, parts[1])
	}
	found, err := loadInvitations(c.App, c, db, where+" ORDER BY i.id"+lock, args...)
	if err != nil {
		return nil, nil, err
	}
	for _, i := range found {
		if !matches(c.App, i, token) {
			continue
		}
		if expired(c.App, i) || user.PasswordTemp == "" || !hash.Check(password, user.PasswordTemp) {
			return nil, nil, nil
		}
		i.alreadyMember = user.Membership(i.team) != nil
		return user, i, nil
	}
	return nil, nil, nil
}

func refuseLink(c *webauth.Context) *webauth.Response {
	c.Session.Flash("error", invitationRevoked)
	return c.Redirect(c.Path("login"))
}

func renderInvitation(c *webauth.Context, i *invitation, action, token string) (*webauth.Response, error) {
	role := i.role
	if role != "" {
		role = strings.ToUpper(role[:1]) + role[1:]
	}
	return c.Render("Invitation/Accept", inertia.P("title", "Coolify", "teamName", i.teamName, "role", role, "alreadyMember", i.alreadyMember, "formAction", action, "token", webauth.Nullable(token)))
}

// MagicLink only shows the invitation, so that a mail scanner that opens the link does not use it.
func MagicLink(c *webauth.Context) (*webauth.Response, error) {
	token := c.Input.String("token")
	user, i, err := magicLink(c, c.App.DB, token, "")
	if err != nil {
		return nil, err
	}
	if user == nil {
		return refuseLink(c), nil
	}
	return renderInvitation(c, i, c.RouteURL("auth.link.accept"), token)
}

func AcceptMagicLink(c *webauth.Context) (*webauth.Response, error) {
	token := c.Input.String("token")
	var user *webauth.User
	var i *invitation
	hashed, err := webauth.HashPasswordTemp(webauth.UnusablePassword())
	if err != nil {
		return nil, err
	}
	err = c.App.Write.InTx(c, func(u *apiwrite.Unit) (err error) {
		if user, i, err = magicLink(c, u.Tx, token, " FOR UPDATE OF i"); err != nil || user == nil {
			return err
		}
		if !i.alreadyMember {
			if err := i.join(u, user.ID); err != nil {
				return err
			}
		}
		// Only an emailed token proves the address. The admin who invites can use a copied link.
		if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE users SET password=$2,email_verified_at=CASE WHEN $3 THEN COALESCE(email_verified_at,$4::timestamp) ELSE email_verified_at END,updated_at=$4 WHERE id=$1`,
			user.ID, hashed, i.via == "email", c.App.Timestamp()); err != nil {
			return err
		}
		_, err = u.Tx.ExecContext(u.Ctx, `DELETE FROM team_invitations WHERE id=$1`, i.id)
		return err
	})
	if err != nil {
		return nil, err
	}
	if user == nil {
		return refuseLink(c), nil
	}
	// The browser can hold the session of another user.
	if c.User != nil {
		if err := c.Logout(); err != nil {
			return nil, err
		}
	} else {
		c.Session.Invalidate()
	}
	if err := c.App.Sessions.DestroyUser(c, user.ID); err != nil {
		return nil, err
	}
	if user, err = webauth.LoadUser(c, c.App.DB, "id=$1", user.ID); err != nil {
		return nil, err
	}
	if err := c.Login(user, false); err != nil {
		return nil, err
	}
	c.Session.SetTeamID(i.team)
	i.auditAccepted(c, user)
	return c.Redirect(c.Path("dashboard")), nil
}

// ownInvitation finds an invitation for the signed-in user.
func ownInvitation(c *webauth.Context) (*invitation, error) {
	found, err := loadInvitations(c.App, c, c.App.DB, "i.uuid=$1", c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, webauth.Missing("TeamInvitation")
	}
	i := found[0]
	var user int64
	var created, verified bool
	err = c.App.DB.QueryRowContext(c, `SELECT id,COALESCE(created_by_invitation,false),email_verified_at IS NOT NULL FROM users WHERE email=$1`, i.email).Scan(&user, &created, &verified)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, webauth.Missing("User")
	}
	if err != nil {
		return nil, err
	}
	refuse := func(message string) (*invitation, error) {
		return nil, &webauth.Abort{Status: http.StatusBadRequest, Message: message}
	}
	needsLink := created || !verified
	hasLink := needsLink && matches(c.App, i, c.Input.String("token"))
	switch {
	case user != c.User.ID:
		return refuse("You are not allowed to accept this invitation.")
	case c.User.ForcePasswordReset:
		// A magic link session accepts only the invitation of its own link, until the user sets a password.
		return refuse("Set your password before you accept another invitation.")
	case created && !hasLink:
		// The admin who invited can know the password of this account, so the login does not prove who uses it.
		return refuse("Open the invitation link that you received, or reset your password through email.")
	case needsLink && !hasLink:
		// Anybody can register with the address of somebody else.
		return refuse("Verify your email address, or open the invitation link that you received. If the link does not work, ask the team admin who invited you for a new link.")
	case expired(c.App, i):
		if _, err := c.App.DB.ExecContext(c, `DELETE FROM team_invitations WHERE id=$1`, i.id); err != nil {
			return nil, err
		}
		return refuse("Invitation expired.")
	}
	i.alreadyMember, i.withToken = c.User.Membership(i.team) != nil, needsLink
	return i, nil
}

func Invitation(c *webauth.Context) (*webauth.Response, error) {
	i, err := ownInvitation(c)
	if err != nil {
		return nil, err
	}
	token := ""
	if i.withToken {
		token = c.Query("token")
	}
	return renderInvitation(c, i, c.RouteURL("team.invitation.accept", "uuid", i.uuid), token)
}

func AcceptInvitation(c *webauth.Context) (*webauth.Response, error) {
	i, err := ownInvitation(c)
	if err != nil {
		return nil, err
	}
	err = c.App.Write.InTx(c, func(u *apiwrite.Unit) error {
		// Another request can use the invitation at the same time.
		result, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_invitations WHERE id=$1`, i.id)
		if err != nil {
			return err
		}
		if deleted, err := result.RowsAffected(); err != nil || deleted == 0 {
			return cmp.Or(err, error(webauth.Missing("TeamInvitation")))
		}
		if i.alreadyMember {
			return nil
		}
		return i.join(u, c.User.ID)
	})
	if err != nil {
		return nil, err
	}
	i.auditAccepted(c, c.User)
	if !i.alreadyMember {
		if c.User, err = webauth.LoadUser(c, c.App.DB, "id=$1", c.User.ID); err != nil {
			return nil, err
		}
		if err := c.OpenTeam(c.User.TeamByID(i.team)); err != nil {
			return nil, err
		}
	}
	return c.Redirect(c.Path("team.index")), nil
}
