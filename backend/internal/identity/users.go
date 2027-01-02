// Package identity creates the accounts of users, checks and hashes passwords, and takes an account back for the owner of its address.
package identity

import (
	"errors"
	"regexp"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/models"
)

var invalidNameCharacters = regexp.MustCompile(`[^\p{L}\p{M}\p{N}\s\x{0b}\x{85}\x{a0}\p{Z}\-_.@/&()#,:+]`)

// PersonalTeamName is Team::personalTeamName().
func PersonalTeamName(user string) string {
	letters := []rune(invalidNameCharacters.ReplaceAllString(apiwrite.StripTags(user), ""))
	name := phpvalue.Trim(string(letters[:min(len(letters), 250)]))
	if name == "" {
		return "Personal Team"
	}
	return name + " Team"
}

// CreatePersonalTeam makes the user the owner of a new personal team, or of the root team for the user 0.
func CreatePersonalTeam(u *apiwrite.Unit, user int64, name string) (int64, error) {
	if user == 0 {
		result, err := u.Tx.ExecContext(u.Ctx, `UPDATE team_user SET role='owner' WHERE team_id=0 AND user_id=0`)
		if err != nil {
			return 0, err
		}
		if changed, err := result.RowsAffected(); err != nil || changed > 0 {
			return 0, err
		}
		_, err = u.Tx.ExecContext(u.Ctx, `INSERT INTO team_user(team_id,user_id,role) VALUES(0,0,'owner')`)
		return 0, err
	}
	team, err := models.Create[models.Team](u.Ctx, apiwrite.M("name", PersonalTeamName(name), "personal_team", true, "show_boarding", true))
	if err != nil {
		return 0, err
	}
	return team.ID, JoinTeam(u, user, team.ID, "owner", nil)
}

// JoinTeam is $user->teams()->attach(). access is the JSON of the grants, or nil.
func JoinTeam(u *apiwrite.Unit, user, team int64, role string, access any) error {
	_, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO team_user(team_id,user_id,role,access) VALUES($1,$2,$3,$4)`, team, user, role, access)
	return err
}

// CreateRoot creates the first user for RootUserSeeder. The root team must exist. The user never sees the popup of the
// installed release, also when that release has none.
func CreateRoot(u *apiwrite.Unit, name, email, password, version string) error {
	_, _, err := CreateUser(u, name, email, password, u.Now().UTC().Format("2006-01-02 15:04:05"), version, true)
	return err
}

func CreateUser(u *apiwrite.Unit, name, email, password, now, announcement string, first bool) (user, team int64, err error) {
	hashed, err := HashPassword(password)
	if err != nil {
		return 0, 0, err
	}
	if first {
		_, err = u.Tx.ExecContext(u.Ctx, `INSERT INTO users(id,name,email,password,created_at,updated_at) VALUES(0,$1,$2,$3,$4,$4)`, name, phpvalue.ASCIILower(email), hashed, now)
	} else {
		err = u.Tx.QueryRowContext(u.Ctx, `INSERT INTO users(name,email,password,created_at,updated_at) VALUES($1,$2,$3,$4,$4) RETURNING id`,
			name, phpvalue.ASCIILower(email), hashed, now).Scan(&user)
	}
	if err != nil {
		return 0, 0, err
	}
	if announcement != "" {
		if _, err := models.Create[models.UserChangelogRead](u.Ctx, apiwrite.M("user_id", user, "release_tag", "announcement:"+announcement, "read_at", now)); err != nil {
			return 0, 0, err
		}
	}
	if !first {
		team, err = CreatePersonalTeam(u, user, name)
		return user, team, err
	}
	root, err := models.Load[models.Team](u.Ctx, "id=$1", 0)
	if err != nil {
		return 0, 0, err
	}
	if root == nil {
		return 0, 0, errors.New("the root team does not exist")
	}
	if err := models.Update(u.Ctx, root, apiwrite.M("name", "Root Team", "personal_team", true, "show_boarding", true)); err != nil {
		return 0, 0, err
	}
	if _, err := CreatePersonalTeam(u, 0, name); err != nil {
		return 0, 0, err
	}
	settings, err := models.Load[models.InstanceSettings](u.Ctx, "id=$1", 0)
	if err != nil {
		return 0, 0, err
	}
	return 0, 0, models.Update(u.Ctx, settings, apiwrite.M("is_registration_enabled", false))
}

// VerifyNewAccount is SendVerificationEmailJob::dispatchForNewAccount(). A new account does not prove its address, whatever the
// way of the sign-up, and Coolify Cloud opens only for a user with a proved one. The root user (id 0) needs no link.
func VerifyNewAccount(u *apiwrite.Unit, id int64) {
	if u.Cloud && id != 0 {
		u.Dispatch(handoff.Job{Class: `App\Jobs\SendVerificationEmailJob`, Args: handoff.Args{"user": handoff.Model("User", id)}})
	}
}
