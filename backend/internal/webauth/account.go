package webauth

import (
	"errors"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/websession"

	"go.laravel.com/hash"
)

var invalidNameCharacters = regexp.MustCompile(`[^\p{L}\p{M}\p{N}\s\x{0b}\x{85}\x{a0}\p{Z}\-_.@/&()#,:+]`)

// personalTeamName is Team::personalTeamName().
func personalTeamName(user string) string {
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
	team, err := u.Create("team", apiwrite.M("name", personalTeamName(name), "personal_team", true, "show_boarding", true))
	if err != nil {
		return 0, err
	}
	return team.ID(), join(u, user, team.ID(), "owner", nil)
}

// join is $user->teams()->attach(). access is the JSON of the grants, or nil.
func join(u *apiwrite.Unit, user, team int64, role string, access any) error {
	_, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO team_user(team_id,user_id,role,access) VALUES($1,$2,$3,$4)`, team, user, role, access)
	return err
}

// createUser inserts a user with the events of User::boot(): the installed release is read, and the user gets a
// personal team. The first user gets the id 0, the root team, and turns off the registration.
func (c *Context) createUser(u *apiwrite.Unit, name, email, password string, first bool) (user, team int64, err error) {
	announcement := ""
	if c.App.Table.Announcements[c.App.Version] != nil {
		announcement = c.App.Version
	}
	return createUser(u, name, email, password, c.App.timestamp(), announcement, first)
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
		_, err = u.Tx.ExecContext(u.Ctx, `INSERT INTO users(id,name,email,password,created_at,updated_at) VALUES(0,$1,$2,$3,$4,$4)`, name, asciiLower(email), hashed, now)
	} else {
		err = u.Tx.QueryRowContext(u.Ctx, `INSERT INTO users(name,email,password,created_at,updated_at) VALUES($1,$2,$3,$4,$4) RETURNING id`,
			name, asciiLower(email), hashed, now).Scan(&user)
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

// recreatePersonalTeam is User::recreate_personal_team(), for a user without a team.
func (c *Context) recreatePersonalTeam(user *User) error {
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
	fresh, err := loadUser(c, c.App.DB, "id=$1", user.ID)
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

// unusablePassword is a password that nobody knows.
func unusablePassword() string { return websession.Random(64) }
