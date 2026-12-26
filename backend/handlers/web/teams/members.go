package teams

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/inertia"
	"app/internal/notify"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/websession"
	"app/internal/webshell"
)

// ranks is App\Enums\Role::rank().
var ranks = map[string]int{"member": 1, "admin": 2, "owner": 3}

const roles = "member,admin,owner"

func Members(c *webauth.Context) (*webauth.Response, error) {
	team, admin := c.Team, c.Team.Admin()
	layout, err := teamLayout(c, team)
	if err != nil {
		return nil, err
	}
	type member struct {
		id                int64
		name, email, role string
		picture           webauth.Image
		twoFactor         bool
		access            []byte
	}
	list := []member{}
	err = webshell.Rows(c, `SELECT users.id,users.name,users.email,COALESCE(team_user.role,''),COALESCE(users.avatar_path,''),COALESCE(users.avatar_storage_type,''),users.avatar_s3_storage_id,
 users.updated_at,users.two_factor_confirmed_at IS NOT NULL,team_user.access FROM users INNER JOIN team_user ON users.id=team_user.user_id WHERE team_user.team_id=$1`, func(rows *sql.Rows) error {
		var m member
		var updated sql.NullTime
		err := rows.Scan(&m.id, &m.name, &m.email, &m.role, &m.picture.Path, &m.picture.Storage, &m.picture.StorageID, &updated, &m.twoFactor, &m.access)
		m.picture.Version = updated.Time.Unix()
		list = append(list, m)
		return err
	}, team.ID)
	if err != nil {
		return nil, err
	}
	rows, open := []inertia.Props{}, 0
	for _, m := range list {
		var avatar, twoFactor, summary, editor any
		if m.id == c.User.ID {
			avatar, err = c.ImageURL(m.picture, "profile.avatar")
		} else {
			avatar, err = c.ImageURL(m.picture, "team.member.avatar", "user_id", strconv.FormatInt(m.id, 10))
		}
		if err != nil {
			return nil, err
		}
		if admin {
			twoFactor = m.twoFactor
			if m.role == "member" {
				grants, isDefault := storedGrants(m.access)
				summary, editor = accessSummary(grants, isDefault), accessRows(grants)
			}
		}
		if !m.twoFactor {
			open++
		}
		rows = append(rows, inertia.P("id", m.id, "name", m.name, "email", m.email, "role", m.role, "roleRank", ranks[m.role], "avatarUrl", avatar,
			"initial", webaction.Initial(m.name, m.email), "twoFactor", twoFactor, "accessSummary", summary, "accessRows", editor))
	}
	var count, editor, form, pending any
	if admin {
		count = open
		if editor, err = accessEditor(c, team.ID); err != nil {
			return nil, err
		}
		if form, err = inviteForm(c, team); err != nil {
			return nil, err
		}
		if pending, err = pendingInvitations(c, team.ID); err != nil {
			return nil, err
		}
	}
	return c.Render("Team/Members", inertia.P("title", "Team Members | Coolify", "teamLayout", layout, "team", inertia.P("id", team.ID, "name", team.Name), "authId", c.User.ID,
		"actorRole", team.Role, "canManageMembers", admin, "canManageInvitations", admin, "members", rows, "membersWithoutTwoFactorCount", count, "accessEditor", editor,
		"invite", form, "invitations", pending))
}

// instanceMail tells whether is_transactional_emails_enabled().
func instanceMail(c *webauth.Context) (enabled bool, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		settings, err := u.List("instance_settings", "id", "id=0")
		enabled = len(settings) > 0 && notify.Provider(settings[0]) != ""
		return err
	})
	return enabled, err
}

func inviteForm(c *webauth.Context, team *webauth.Team) (inertia.Props, error) {
	enabled, err := instanceMail(c)
	if err != nil {
		return nil, err
	}
	email, options := "", []inertia.Props{}
	if c.App.Env == "local" {
		email = "test3@example.com"
	}
	if team.Role == "owner" {
		options = append(options, inertia.P("value", "owner", "label", "Owner"))
	}
	options = append(options, inertia.P("value", "admin", "label", "Admin"), inertia.P("value", "member", "label", "Member"))
	return inertia.P("email", email, "grants", []inertia.Props{inertia.P("scope", "team", "uuid", nil, "levels", []string{"read"})}, "summary", accessSummary(defaultGrants, false),
		"rows", accessRows(defaultGrants), "roleOptions", options, "emailEnabled", enabled, "showEmailWarning", !enabled && c.User.InstanceAdmin()), nil
}

func pendingInvitations(c *webauth.Context, team int64) ([]inertia.Props, error) {
	out := []inertia.Props{}
	return out, webshell.Rows(c, `SELECT id,email,via,role,access,link FROM team_invitations WHERE team_id=$1`, func(rows *sql.Rows) error {
		var id int64
		var email, via, role, sealed string
		var access []byte
		if err := rows.Scan(&id, &email, &via, &role, &access, &sealed); err != nil {
			return err
		}
		link, err := cryptreader.String(c.App.Crypt, sealed)
		if err != nil {
			return err
		}
		var summary any
		if role == "member" {
			grants, isDefault := storedGrants(access)
			summary = accessSummary(grants, isDefault)
		}
		out = append(out, inertia.P("id", id, "email", email, "via", via, "role", role, "roleRank", ranks[role], "accessSummary", summary, "link", link))
		return nil
	}, team)
}

// member is a user in a team at the time of the request.
type member struct {
	id   int64
	name string
	role string
}

// lockMember finds a member of the team, else 404. It locks the membership until the end of the transaction.
func lockMember(u *apiwrite.Unit, team, id int64) (*member, error) {
	m := &member{id: id}
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT users.name,COALESCE(team_user.role,'') FROM users JOIN team_user ON users.id=team_user.user_id
 WHERE team_user.team_id=$1 AND users.id=$2 FOR UPDATE OF team_user`, team, id).Scan(&m.name, &m.role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, webauth.Missing("User")
	}
	return m, err
}

// memberForm validates the form of a row and checks that the user is in the team.
func memberForm(c *webauth.Context, rules ...apiwrite.FieldRules) (*webauth.Team, apiwrite.Input, error) {
	team, err := formTeam(c)
	form := c.Form()
	if err != nil {
		return nil, form, err
	}
	if errs := form.Validate(nil, append([]apiwrite.FieldRules{apiwrite.F("memberId", "required|integer")}, rules...)...); errs.Any() {
		return nil, form, webauth.Errors(errs)
	}
	return team, form, nil
}

const refusedRole = webaction.Refusal("You are not authorized to perform this action.")

func UpdateRole(c *webauth.Context) (*webauth.Response, error) {
	team, form, err := memberForm(c, apiwrite.F("role", "required|in:"+roles))
	if err != nil {
		return nil, err
	}
	role := form.Text("role")
	return changeMember(c, team, form, func(u *apiwrite.Unit, m *member) error {
		minimum := ranks["admin"]
		if role == "owner" {
			minimum = ranks["owner"]
		}
		if ranks[team.Role] < minimum || ranks[m.role] > ranks[team.Role] {
			return refusedRole
		}
		if role != "owner" && m.id == 0 && team.ID == 0 {
			return webaction.Refusal("The root user must stay an owner of the root team.")
		}
		// A member gets the default team-wide access again.
		if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE team_user SET role=$3::varchar,access=CASE WHEN $3::varchar='member' THEN NULL ELSE access END WHERE team_id=$1 AND user_id=$2`, team.ID, m.id, role); err != nil {
			return err
		}
		if ranks[role] < ranks[m.role] {
			if err := accounts.RevokeTokens(u, "role_lowered", "tokenable_id=$2 AND team_id=$3", m.id, strconv.FormatInt(team.ID, 10)); err != nil {
				return err
			}
		}
		return u.Audit("ui.team_member.role_updated", apiwrite.M("team_id", team.ID, "member_id", m.id, "member_name", m.name, "role", role))
	})
}

func RemoveMember(c *webauth.Context) (*webauth.Response, error) {
	team, form, err := memberForm(c)
	if err != nil {
		return nil, err
	}
	return changeMember(c, team, form, func(u *apiwrite.Unit, m *member) error {
		if ranks[team.Role] < ranks["admin"] || ranks[m.role] > ranks[team.Role] {
			return refusedRole
		}
		if m.id == 0 && team.ID == 0 {
			return webaction.Refusal("The root user cannot be removed from the root team.")
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_user WHERE team_id=$1 AND user_id=$2`, team.ID, m.id); err != nil {
			return err
		}
		if err := accounts.RevokeTokens(u, "removed_from_team", "tokenable_id=$2 AND team_id=$3", m.id, strconv.FormatInt(team.ID, 10)); err != nil {
			return err
		}
		if err := accounts.ForgetTeam(u, m.id, team.ID); err != nil {
			return err
		}
		id := strconv.FormatInt(m.id, 10)
		u.ForgetCache("team:" + id)
		u.ForgetCache("user:" + id + ":team:" + strconv.FormatInt(team.ID, 10))
		return u.Audit("ui.team_member.removed", apiwrite.M("team_id", team.ID, "member_id", m.id, "member_name", m.name))
	})
}

func changeMember(c *webauth.Context, team *webauth.Team, form apiwrite.Input, change func(*apiwrite.Unit, *member) error) (*webauth.Response, error) {
	missing := false
	err := c.Write(func(u *apiwrite.Unit) error {
		m, err := lockMember(u, team.ID, apiwrite.Int(form.Get("memberId")))
		if err != nil {
			missing = true
			return err
		}
		if !team.Admin() {
			return webauth.Forbidden
		}
		return change(u, m)
	})
	if missing {
		return nil, err
	}
	if err != nil {
		return webaction.AnswerError(c, err)
	}
	return c.JSON(http.StatusOK, []any{})
}

func UpdateAccess(c *webauth.Context) (*webauth.Response, error) {
	team, form, err := memberForm(c, apiwrite.F("grants", "present|array"))
	if err != nil {
		return nil, err
	}
	if !team.Admin() {
		return nil, webauth.Forbidden
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		m, err := lockMember(u, team.ID, apiwrite.Int(form.Get("memberId")))
		if gone := (*webauth.Abort)(nil); errors.As(err, &gone) || err == nil && m.role != "member" {
			return webauth.NotFound
		}
		if err != nil {
			return err
		}
		grants, err := validGrants(c, team.ID, form.Get("grants"))
		if err != nil {
			return err
		}
		raw, err := apiwrite.Encode(grantsJSON(grants))
		if err != nil {
			return err
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE team_user SET access=$3::json WHERE team_id=$1 AND user_id=$2`, team.ID, m.id, string(raw)); err != nil {
			return err
		}
		return u.Audit("ui.team_member.access_updated", apiwrite.M("team_id", team.ID, "member_id", m.id, "member_name", m.name, "access", grantsJSON(grants)))
	})
	if err != nil {
		return nil, err
	}
	return webaction.AnswerToast(c, "success", "Access saved.")
}

// CheckInvitationAccess answers the grants of the invite form. It stores nothing.
func CheckInvitationAccess(c *webauth.Context) (*webauth.Response, error) {
	team, err := formTeam(c)
	if err != nil {
		return nil, err
	}
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("grants", "present|array")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if !team.Admin() {
		return nil, webauth.Forbidden
	}
	grants, err := validGrants(c, team.ID, form.Get("grants"))
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("access", grantsJSON(grants), "summary", accessSummary(grants, false), "rows", accessRows(grants)))
}

// randomPassword is Str::password(): 32 letters, numbers and symbols.
func randomPassword() (string, error) {
	const letters, numbers, symbols = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", "0123456789", "~!#$%^&*()-_.,<>?/\\{}[]|:;"
	out := []byte{}
	for i := range 32 {
		set := letters + numbers + symbols
		if i < 3 {
			set = []string{letters, numbers, symbols}[i]
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			return "", err
		}
		out = append(out, set[n.Int64()])
	}
	for i := len(out) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", err
		}
		out[i], out[n.Int64()] = out[n.Int64()], out[i]
	}
	return string(out), nil
}

func Invite(c *webauth.Context) (*webauth.Response, error) {
	team, err := formTeam(c)
	if err != nil {
		return nil, err
	}
	form, mailed := c.Form(), c.Input["via"] == "email"
	var link, message string
	email := apiwrite.Lower(form.Text("email"))
	switch {
	case !team.Admin():
		err = webauth.Forbidden
	default:
		if errs := form.Validate(nil, apiwrite.F("email", "required|email"), apiwrite.F("role", "required|in:"+roles)); errs.Any() {
			err = webauth.Errors(errs)
		} else {
			link, message, err = createInvitation(c, team, email, form.Text("role"), form.Get("access"), mailed)
		}
	}
	if err == nil && message == "" && mailed {
		err = mailInvitation(c, team, email, link)
	}
	if err != nil {
		text, ok := webaction.ErrorText(c, err)
		if apiwrite.IsUniqueViolation(err) {
			return webaction.AnswerToast(c, "error", "Duplicate entry found. Please use a different name.")
		}
		if !ok {
			return nil, err
		}
		// PHP adds the message to itself.
		return webaction.AnswerToast(c, "error", text+" "+text)
	}
	if message != "" {
		return webaction.AnswerToast(c, "error", message)
	}
	if mailed {
		return webaction.AnswerToast(c, "success", "Invitation sent via email.")
	}
	return webaction.AnswerToast(c, "success", "Invitation link generated.")
}

// createInvitation is App\Actions\Team\CreateTeamInvitation. message is an error for the toast.
func createInvitation(c *webauth.Context, team *webauth.Team, email, role string, asked any, mailed bool) (link, message string, err error) {
	if team.Role == "admin" && role == "owner" {
		return "", "", webaction.Refusal("Admins cannot invite owners.")
	}
	var access any
	if role == "member" {
		grants := grantsFrom(asked)
		valid, err := targets(c, team.ID)
		if err != nil {
			return "", "", err
		}
		if slices.ContainsFunc(grants, func(g grant) bool { return len(g.levels) == 0 || !slices.Contains(valid, g.target()) }) {
			return "", "", webaction.Refusal("Choose valid member access.")
		}
		access = grantsJSON(grants)
	}
	settings, err := notify.InstanceSettings(c, webshell.Jobs(c))
	if err != nil {
		return "", "", err
	}
	base := strings.TrimRight(notify.BaseURL(settings), "/")
	err = c.Write(func(u *apiwrite.Unit) error {
		if taken, err := u.Exists("users JOIN team_user ON users.id=team_user.user_id WHERE team_user.team_id=$1 AND users.email=$2", team.ID, email); err != nil {
			return err
		} else if taken {
			message = email + " is already a member of " + team.Name + "."
			return nil
		}
		old, err := u.Load("team_invitation", "team_id=$1 AND email=$2", team.ID, email)
		if err != nil {
			return err
		}
		if old != nil {
			if valid, err := u.Exists("team_invitations WHERE id=$1 AND created_at>=$2::timestamp", old.ID(), u.Now().UTC().Add(-accounts.InvitationLifetime).Format(time.DateTime)); err != nil {
				return err
			} else if valid {
				message = "Pending invitation already exists for " + email + "."
				return nil
			}
			if err := u.Delete(old); err != nil {
				return err
			}
			if err := accounts.DeleteUnused(u, email); err != nil {
				return err
			}
		}
		// The account is read after the expired invitation is gone, because that can delete an unused account.
		uuid := strings.ToLower(websession.Random(32))
		link = base + c.Path("team.invitation.show", "uuid", uuid)
		user, err := u.Load("user", "email=$1", email)
		if err != nil {
			return err
		}
		fresh := user == nil
		if !fresh {
			if fresh, err = accounts.NeedsInvitationLogin(u, user.ID(), team.ID); err != nil {
				return err
			}
		}
		switch {
		case fresh:
			password, err := randomPassword()
			if err != nil {
				return err
			}
			if err := inviteAccount(c, u, email, password); err != nil {
				return err
			}
			link = base + c.Path("auth.link") + "?token=" + url.QueryEscape(c.App.Crypt.EncryptString(email+"@@@"+uuid+"@@@"+password))
		case apiwrite.Bool(user.Get("created_by_invitation")) || user.Raw("email_verified_at") == nil:
			// The login does not prove who uses this account, so it accepts only with the token of this link.
			link += "?token=" + websession.Random(64)
		}
		via := "link"
		if mailed {
			via = "email"
		}
		if _, err := u.Create("team_invitation", apiwrite.M("team_id", team.ID, "uuid", uuid, "email", email, "role", role, "link", link, "via", via, "access", access)); err != nil {
			return err
		}
		return u.Audit("ui.team_invitation.created", apiwrite.M("team_id", team.ID, "invitation_uuid", uuid, "invitation_email", email, "role", role, "via", via, "access", access))
	})
	return link, message, err
}

func mailInvitation(c *webauth.Context, team *webauth.Team, email, link string) error {
	d := webshell.Jobs(c)
	settings, err := notify.InstanceSettings(c, d)
	if err != nil {
		return err
	}
	if notify.Provider(settings) == "" {
		return webaction.Refusal("No email settings found.")
	}
	if err := notify.SendInstance(c, d, settings, notify.TeamInvitation(team.Name, link), false, email, ""); err != nil {
		return webaction.Refusal(err.Error())
	}
	return nil
}

func RevokeInvitation(c *webauth.Context) (*webauth.Response, error) {
	team, err := formTeam(c)
	if err != nil {
		return nil, err
	}
	missing := errors.New("the invitation is gone")
	err = c.Write(func(u *apiwrite.Unit) error {
		if !team.Admin() {
			return missing
		}
		invitation, err := u.Load("team_invitation", "team_id=$1 AND id=$2", team.ID, apiwrite.Int(c.Form().Get("invitationId")))
		if err != nil || invitation == nil {
			return errors.Join(err, missing)
		}
		if err := u.Delete(invitation); err != nil {
			return err
		}
		if err := accounts.DeleteUnused(u, invitation.Text("email")); err != nil {
			return err
		}
		return u.Audit("ui.team_invitation.revoked", apiwrite.M("team_id", team.ID, "invitation_uuid", invitation.UUID(), "invitation_email", invitation.Text("email")))
	})
	switch {
	case errors.Is(err, missing):
		return webaction.AnswerToast(c, "error", "Invitation not found.")
	case err != nil:
		return nil, err
	}
	return webaction.AnswerToast(c, "success", "Invitation revoked.")
}
