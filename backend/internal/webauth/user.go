package webauth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/sqltext"
	"app/internal/websession"
	"app/models"

	"go.laravel.com/hash"
	"go.laravel.com/str"
)

const (
	loginKey    = websession.LoginKey
	rememberKey = "remember_web_59ba36addc2b2f9401580f014c7f58ea4e30989d"
	passwordKey = "password_hash_web"
)

// User is a row of the users table.
type User struct {
	ID                 int64
	Name, Email        string
	Avatar             Image
	TwoFactor          bool // enabled and confirmed
	ForcePasswordReset bool
	Verified           bool // the user proved the email address
	currentTeam        *int64
	password           string
	rememberToken      string
	secret, recovery   string
	teams              []*Team
}

// Team is a membership of the user.
type Team struct {
	ID                int64
	Name, Role        string
	Avatar            Image
	ShowBoarding      bool
	TwoFactorRequired bool
	access            []byte
	// closed is set while the user lacks the two-factor authentication that the team requires.
	closed bool
}

// Image is an avatar or an icon. Version is the time of the last change of its record.
type Image struct {
	Path, Storage string
	StorageID     *int64
	Version       int64
}

// ImageURL returns the CDN URL of an image on S3, or else the URL of the route that streams it. It returns nil without
// an image.
func (c *Context) ImageURL(image Image, route string, params ...string) (any, error) {
	if image.Path == "" || image.Path == "0" {
		return nil, nil
	}
	version := strconv.FormatInt(image.Version, 10)
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	if image.Storage == "s3" && image.StorageID != nil && *image.StorageID != 0 && settings.ImageCDN != "" {
		usable, err := models.Exists[models.S3Storage](c, "id=$1 AND team_id=0 AND is_usable", *image.StorageID)
		if err != nil {
			return nil, err
		}
		if usable {
			return strings.TrimRight(settings.ImageCDN, "/") + "/" + strings.TrimLeft(image.Path, "/") + "?v=" + version, nil
		}
	}
	return c.RouteURL(route, params...) + "?v=" + version, nil
}

func (t *Team) Admin() bool { return t.Role == "admin" || t.Role == "owner" }

type Queryer interface {
	QueryRowContext(context.Context, sqltext.SQL, ...any) *sql.Row
	QueryContext(context.Context, sqltext.SQL, ...any) (*sql.Rows, error)
}

func LoadUser(ctx context.Context, db Queryer, where sqltext.SQL, arg any) (*User, error) {
	u := &User{}
	var updated sql.NullTime
	err := db.QueryRowContext(ctx, `SELECT id,name,email,COALESCE(avatar_path,''),COALESCE(avatar_storage_type,''),avatar_s3_storage_id,updated_at,COALESCE(force_password_reset,false),current_team_id,
 COALESCE(password,''),COALESCE(remember_token,''),COALESCE(two_factor_secret,''),COALESCE(two_factor_recovery_codes,''),two_factor_confirmed_at IS NOT NULL,email_verified_at IS NOT NULL
 FROM users WHERE `+where, arg).Scan(&u.ID, &u.Name, &u.Email, &u.Avatar.Path, &u.Avatar.Storage, &u.Avatar.StorageID, &updated, &u.ForcePasswordReset, &u.currentTeam,
		&u.password, &u.rememberToken, &u.secret, &u.recovery, &u.TwoFactor, &u.Verified)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.Avatar.Version = updated.Time.Unix()
	rows, err := db.QueryContext(ctx, `SELECT teams.id,teams.name,COALESCE(teams.avatar_path,''),COALESCE(teams.avatar_storage_type,''),teams.avatar_s3_storage_id,teams.updated_at,teams.show_boarding,
 COALESCE(teams.is_two_factor_required,false),team_user.role,team_user.access
 FROM teams INNER JOIN team_user ON teams.id=team_user.team_id WHERE team_user.user_id=$1 ORDER BY team_user.id`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		t := &Team{}
		if err := rows.Scan(&t.ID, &t.Name, &t.Avatar.Path, &t.Avatar.Storage, &t.Avatar.StorageID, &updated, &t.ShowBoarding, &t.TwoFactorRequired, &t.Role, &t.access); err != nil {
			return nil, err
		}
		t.Avatar.Version = updated.Time.Unix()
		u.teams = append(u.teams, t)
	}
	return u, rows.Err()
}

// Teams are all memberships, for lists. Look for records in OpenTeams.
func (u *User) Teams() []*Team { return u.teams }

// OpenTeams are the teams whose records the user can work with.
func (u *User) OpenTeams() []*Team {
	return slices.DeleteFunc(slices.Clone(u.teams), func(t *Team) bool { return t.closed })
}

// TeamByID returns one of OpenTeams, or nil.
func (u *User) TeamByID(id int64) *Team {
	if t := u.Membership(id); t != nil && !t.closed {
		return t
	}
	return nil
}

// Membership returns a membership or nil, also when the team requires a two-factor authentication that the user lacks.
func (u *User) Membership(id int64) *Team {
	for _, t := range u.teams {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// InstanceAdmin tells whether the user is an admin or the owner of the root team.
func (u *User) InstanceAdmin() bool {
	root := u.TeamByID(0)
	return root != nil && root.Admin()
}

func (u *User) ResolveStoredTeam() *Team {
	if u.currentTeam != nil {
		if t := u.Membership(*u.currentTeam); t != nil {
			return t
		}
	}
	if len(u.teams) == 1 {
		return u.teams[0]
	}
	return nil
}

// HasPassword tells whether the user can sign in with a password.
func (u *User) HasPassword() bool { return u.password != "" }

// Check compares a password in constant time.
func (u *User) Check(password string) bool {
	return u.password != "" && hash.Check(password, u.password)
}

// cookieHash binds a remember-me cookie and a pending 2FA challenge to the password. The key is the text of APP_KEY.
func (a *App) cookieHash(password string) string {
	mac := hmac.New(sha256.New, []byte(a.Key))
	mac.Write([]byte(password))
	return hex.EncodeToString(mac.Sum(nil))
}

func Same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// authenticate finds the user of the session, or of the remember-me cookie.
func (c *Context) authenticate() error {
	if id, ok := c.Session.Int(loginKey); ok {
		var err error
		if c.User, err = LoadUser(c, c.App.DB, "id=$1", id); err != nil || c.User != nil {
			return err
		}
	}
	parts := strings.Split(c.Cookies.Get(rememberKey), "|")
	if len(parts) < 3 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return nil
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return nil
	}
	user, err := LoadUser(c, c.App.DB, "id=$1", id)
	if err != nil || user == nil || user.rememberToken == "" || !Same(user.rememberToken, parts[1]) {
		return err
	}
	if !Same(c.App.cookieHash(user.password), parts[2]) && (user.password == "" || !Same(user.password, parts[2])) {
		return nil
	}
	c.Session.Put(loginKey, user.ID)
	c.Session.Regenerate()
	c.User = user
	c.AuditLogin("auth.user.login_succeeded", "info", user)
	return nil
}

// authenticateSession is the AuthenticateSession middleware. It refuses a session from before a password change, which a
// request that was open during the change can write back.
func (c *Context) authenticateSession() (*Response, error) {
	if c.User == nil || c.User.password == "" {
		return nil, nil
	}
	current := c.App.cookieHash(c.User.password)
	if !c.Session.Has(passwordKey) {
		c.Session.Put(passwordKey, current)
	}
	if stored := c.Session.String(passwordKey); Same(current, stored) || Same(c.User.password, stored) {
		return nil, nil
	}
	if c.Cookies.Get(rememberKey) != "" {
		c.Cookies.Forget(rememberKey)
	}
	c.User, c.Team, c.left = nil, nil, true
	c.Session.Flush()
	if c.expectsJSON() {
		return c.JSON(http.StatusUnauthorized, map[string]string{"message": "Unauthenticated."})
	}
	return c.Guest(c.Path("login")), nil
}

// Login signs a user in. It replaces the session id, so that an id from before the login gives no access.
func (c *Context) Login(user *User, remember bool) error {
	c.Session.Put(loginKey, user.ID)
	c.Session.Regenerate()
	if user.password != "" {
		c.Session.Put(passwordKey, c.App.cookieHash(user.password))
	} else {
		c.Session.Forget(passwordKey)
	}
	if remember {
		if user.rememberToken == "" {
			token := str.Random(60)
			// Another request can set the token first. Use the stored one.
			err := c.App.DB.QueryRowContext(c, `UPDATE users SET remember_token=CASE WHEN COALESCE(remember_token,'')='' THEN $2 ELSE remember_token END
 WHERE id=$1 RETURNING remember_token`, user.ID, token).Scan(&user.rememberToken)
			if err != nil {
				return err
			}
		}
		c.Cookies.Forever(rememberKey, strconv.FormatInt(user.ID, 10)+"|"+user.rememberToken+"|"+c.App.cookieHash(user.password))
	}
	if !c.left {
		c.User = user
	}
	c.AuditLogin("auth.user.login_succeeded", "info", user)
	c.User = user
	return nil
}

// Logout ends the session and every remember-me cookie of the user.
func (c *Context) Logout() error {
	if err := c.Leave(); err != nil {
		return err
	}
	c.Session.Invalidate()
	return nil
}

// Leave is Auth::logout(). It keeps the other data of the session.
func (c *Context) Leave() error {
	user := c.User
	if c.Cookies.Get(rememberKey) != "" {
		c.Cookies.Forget(rememberKey)
	}
	if user != nil && user.rememberToken != "" {
		if _, err := c.App.DB.ExecContext(c, `UPDATE users SET remember_token=$2 WHERE id=$1`, user.ID, str.Random(60)); err != nil {
			return err
		}
	}
	c.AuditLogin("auth.user.logged_out", "info", user)
	c.User, c.Team, c.left = nil, nil, true
	c.Session.Forget(loginKey)
	return nil
}

// SignOutEverywhere deletes all sessions of a user. Call it after each password change, as App\Traits\DeletesUserSessions
// does. Remember-me cookies stop to work by themselves, because they contain a hash of the password. When Redis fails,
// the change stays saved and a job tries again.
func (c *Context) SignOutEverywhere(user int64) error {
	if c.User != nil && c.User.ID == user {
		c.Session.Invalidate()
		c.User, c.Team = nil, nil
	}
	return c.App.Write.InTx(c, func(u *apiwrite.Unit) error { return u.EndSessions(`SELECT $1::bigint`, user) })
}
