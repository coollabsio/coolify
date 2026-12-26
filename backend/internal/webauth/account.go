package webauth

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/identity"
)

// CreateUser inserts a user with the events of User::boot(): the installed release is read, and the user gets a
// personal team. The first user gets the id 0, the root team, and turns off the registration.
func (c *Context) CreateUser(u *apiwrite.Unit, name, email, password string, first bool) (user, team int64, err error) {
	announcement := ""
	if c.App.Table.Announcements[c.App.Version] != nil {
		announcement = c.App.Version
	}
	return identity.CreateUser(u, name, email, password, c.App.Timestamp(), announcement, first)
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
		_, err := identity.CreatePersonalTeam(u, user.ID, user.Name)
		return err
	})
	if err != nil {
		return err
	}
	fresh, err := LoadUser(c, c.App.DB, "id=$1", user.ID)
	if err == nil && (fresh == nil || len(fresh.teams) == 0) {
		err = errors.New("the user has no team")
	}
	if err == nil {
		user.teams = fresh.teams
	}
	return err
}
