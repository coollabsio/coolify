package webauth

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/websession"

	"go.laravel.com/hash"
	"golang.org/x/crypto/bcrypt"
)

var invalidNameCharacters = regexp.MustCompile(`[^\p{L}\p{M}\p{N}\s\x{0b}\x{85}\x{a0}\p{Z}\-_.@/&()#,:+]`)

// PersonalTeamName is Team::personalTeamName().
func PersonalTeamName(user string) string {
	letters := []rune(invalidNameCharacters.ReplaceAllString(apiwrite.StripTags(user), ""))
	name := strings.Trim(string(letters[:min(len(letters), 250)]), " \t\n\r\x00\x0b")
	if name == "" {
		return "Personal Team"
	}
	return name + " Team"
}

// createPersonalTeam makes the user the owner of a new personal team, or of the root team for the user 0.
func createPersonalTeam(u *apiwrite.Unit, user int64, name string) (int64, error) {
	if user == 0 {
		_, err := u.Tx.ExecContext(u.Ctx, `WITH changed AS (UPDATE team_user SET role='owner' WHERE team_id=0 AND user_id=0 RETURNING 1)
 INSERT INTO team_user(team_id,user_id,role) SELECT 0,0,'owner' WHERE NOT EXISTS(SELECT 1 FROM changed)`)
		return 0, err
	}
	team, err := u.Create("team", apiwrite.M("name", PersonalTeamName(name), "personal_team", true, "show_boarding", true))
	if err != nil {
		return 0, err
	}
	return team.ID(), Join(u, user, team.ID(), "owner", nil)
}

// Join is $user->teams()->attach(). access is the JSON of the grants, or nil.
func Join(u *apiwrite.Unit, user, team int64, role string, access any) error {
	_, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO team_user(team_id,user_id,role,access) VALUES($1,$2,$3,$4)`, team, user, role, access)
	return err
}

// CreateUser inserts a user with the events of User::boot(): the installed release is read, and the user gets a
// personal team. The first user gets the id 0, the root team, and turns off the registration.
func (c *Context) CreateUser(u *apiwrite.Unit, name, email, password string, first bool) (user, team int64, err error) {
	announcement := ""
	if c.App.Table.Announcements[c.App.Version] != nil {
		announcement = c.App.Version
	}
	return createUser(u, name, email, password, c.App.Timestamp(), announcement, first)
}

// CreateRoot creates the first user for RootUserSeeder. The root team must exist. The user never sees the popup of the
// installed release, also when that release has none.
func CreateRoot(u *apiwrite.Unit, name, email, password, version string) error {
	_, _, err := createUser(u, name, email, password, u.Now().UTC().Format("2006-01-02 15:04:05"), version, true)
	return err
}

func createUser(u *apiwrite.Unit, name, email, password, now, announcement string, first bool) (user, team int64, err error) {
	hashed, err := HashPasswordTemp(password)
	if err != nil {
		return 0, 0, err
	}
	if first {
		_, err = u.Tx.ExecContext(u.Ctx, `INSERT INTO users(id,name,email,password,created_at,updated_at) VALUES(0,$1,$2,$3,$4,$4)`, name, AsciiLower(email), hashed, now)
	} else {
		err = u.Tx.QueryRowContext(u.Ctx, `INSERT INTO users(name,email,password,created_at,updated_at) VALUES($1,$2,$3,$4,$4) RETURNING id`,
			name, AsciiLower(email), hashed, now).Scan(&user)
	}
	if err != nil {
		return 0, 0, err
	}
	if announcement != "" {
		if _, err := u.Create("user_changelog_read", apiwrite.M("user_id", user, "release_tag", "announcement:"+announcement, "read_at", now)); err != nil {
			return 0, 0, err
		}
	}
	if !first {
		team, err = createPersonalTeam(u, user, name)
		return user, team, err
	}
	root, err := u.Load("team", "id=$1", 0)
	if err != nil {
		return 0, 0, err
	}
	if root == nil {
		return 0, 0, errors.New("the root team does not exist")
	}
	if err := root.Fill(apiwrite.M("name", "Root Team", "personal_team", true, "show_boarding", true)); err != nil {
		return 0, 0, err
	}
	if err := u.Save(root); err != nil {
		return 0, 0, err
	}
	if _, err := createPersonalTeam(u, 0, name); err != nil {
		return 0, 0, err
	}
	settings, err := u.Load("instance_settings", "id=$1", 0)
	if err != nil {
		return 0, 0, err
	}
	if err := settings.Set("is_registration_enabled", false); err != nil {
		return 0, 0, err
	}
	return 0, 0, u.Save(settings)
}

// RecreatePersonalTeam is User::recreate_personal_team(), for a user without a team.
func (c *Context) RecreatePersonalTeam(user *User) error {
	service := c.App.Write
	if c.User != nil {
		service = c.Acting()
	}
	err := service.InTx(c, func(u *apiwrite.Unit) error {
		// Two requests of the user must not create two teams.
		if _, err := u.Tx.ExecContext(u.Ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE`, user.ID); err != nil {
			return err
		}
		if found, err := u.Exists("team_user WHERE user_id=$1", user.ID); err != nil || found {
			return err
		}
		_, err := createPersonalTeam(u, user.ID, user.Name)
		return err
	})
	if err != nil {
		return err
	}
	fresh, err := LoadUser(c, c.App.DB, "id=$1", user.ID)
	if err == nil && (fresh == nil || len(fresh.TeamsTemp) == 0) {
		err = errors.New("the user has no team")
	}
	if err == nil {
		user.TeamsTemp = fresh.TeamsTemp
	}
	return err
}

// HashPasswordTemp is Hash::make(). bcrypt reads only 72 bytes, and PHP drops the rest.
func HashPasswordTemp(password string) (string, error) {
	return hash.Hasher{Rounds: bcryptRounds()}.Make(password[:min(len(password), 72)])
}

// HashPassword does the same for a command.
func HashPassword(password string) (string, error) { return HashPasswordTemp(password) }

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
	if rounds, err := strconv.Atoi(Setting("BCRYPT_ROUNDS", "10")); err == nil && rounds >= bcrypt.MinCost && rounds <= bcrypt.MaxCost {
		return rounds
	}
	return bcrypt.DefaultCost
}

// AsciiLower is strtolower() of PHP 8, which changes only ASCII letters.
func AsciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// VerifyNewAccount is SendVerificationEmailJob::dispatchForNewAccount(). A new account does not prove its address, whatever the
// way of the sign-up, and Coolify Cloud opens only for a user with a proved one. The root user (id 0) needs no link.
func VerifyNewAccount(u *apiwrite.Unit, id int64) {
	if u.Cloud && id != 0 {
		u.Dispatch(handoff.Job{Class: `App\Jobs\SendVerificationEmailJob`, Args: handoff.Args{"user": handoff.Model("User", id)}})
	}
}

func Atoi(text string) (n int64) {
	_, _ = fmt.Sscan(text, &n)
	return n
}

// NewRememberToken ends the remember-me cookies of a user.
func NewRememberToken() string { return websession.Random(60) }
